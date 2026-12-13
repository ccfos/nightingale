package topology

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"regexp"
	"testing"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	database := regexp.MustCompile("[^a-zA-Z0-9]").ReplaceAllString(t.Name(), "-")
	db, err := gorm.Open(sqlite.Open("file:"+database+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.TopologyDiagram{}, &models.TopologyVersion{}))
	return New(db, t.TempDir(), "", "")
}

func testPNG(t *testing.T) Upload {
	t.Helper()
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 8, 6))))
	return Upload{Name: "预览.png", Body: &data}
}

func testVSD() Upload {
	return Upload{Name: "原图.vsd", Body: bytes.NewReader([]byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1})}
}

func TestTopologyPendingVersionsKeepCurrentAndOriginal(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	first, err := s.AddVersion(ctx, 0, 0, "editor", Metadata{Title: "东院 70%_A", Site: "东院", Category: "network"}, testPNG(t), nil)
	require.NoError(t, err)
	require.Equal(t, first.Source.SHA256, first.Preview.SHA256)
	source := []byte("opaque eddx data")
	second, err := s.AddVersion(ctx, first.DiagramID, 1, "editor", Metadata{}, Upload{Name: "原件.eddx", Body: bytes.NewReader(source)}, nil)
	require.NoError(t, err)
	require.Equal(t, NeedsFile, second.Status)
	require.Equal(t, int64(2), second.Sequence)

	state, err := s.Get(ctx, first.DiagramID, 1)
	require.NoError(t, err)
	require.Equal(t, first.ID, state.Current.ID)
	require.Equal(t, second.ID, state.LatestVersionID)
	require.Equal(t, NeedsFile, state.LatestStatus)
	_, total, err := s.List(ctx, ListQuery{Keyword: "70%_a", Site: "东院", Category: "network"})
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	_, total, err = s.List(ctx, ListQuery{Keyword: "%missing"})
	require.NoError(t, err)
	require.Zero(t, total)
	_, err = s.AddVersion(ctx, first.DiagramID, 1, "editor", Metadata{}, testPNG(t), nil)
	require.ErrorIs(t, err, ErrConflict)

	require.NoError(t, s.SetPreview(ctx, second.DiagramID, second.ID, "reviewer", testPNG(t)))
	state, err = s.Get(ctx, first.DiagramID, 1)
	require.NoError(t, err)
	require.Equal(t, second.ID, state.Current.ID)
	require.Equal(t, "reviewer", state.Current.PreviewBy)
	file, err := s.Open(state.Current.Source)
	require.NoError(t, err)
	got, err := io.ReadAll(file)
	require.NoError(t, file.Close())
	require.NoError(t, err)
	require.Equal(t, source, got)
	require.ErrorIs(t, s.SetPreview(ctx, second.DiagramID, second.ID, "reviewer", testPNG(t)), ErrConflict)
	_, err = s.Version(ctx, second.DiagramID+1, second.ID)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	require.NoError(t, s.Delete(ctx, state.ID, state.Revision, "editor"))
	_, err = s.Version(ctx, second.DiagramID, second.ID)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestTopologyConversionRetryAndLatePreview(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	s.convert = func(context.Context, string, string) error { return errors.New("fixture conversion failure") }
	visio, err := s.AddVersion(ctx, 0, 0, "editor", Metadata{Title: "Plan", Category: "logical"}, testVSD(), nil)
	require.NoError(t, err)
	require.Equal(t, Converting, visio.Status)
	handled, err := s.processNext(ctx)
	require.True(t, handled)
	require.NoError(t, err)
	failed, err := s.Version(ctx, visio.DiagramID, visio.ID)
	require.NoError(t, err)
	require.Equal(t, Failed, failed.Status)
	require.NoError(t, s.Retry(ctx, visio.DiagramID, visio.ID))
	newer, err := s.AddVersion(ctx, visio.DiagramID, 1, "editor", Metadata{}, testPNG(t), nil)
	require.NoError(t, err)
	s.convert = func(context.Context, string, string) error {
		// A manual publication succeeds while conversion is in progress and invalidates the claim.
		require.NoError(t, s.SetPreview(ctx, visio.DiagramID, visio.ID, "editor", testPNG(t)))
		return errors.New("late fixture conversion failure")
	}
	handled, err = s.processNext(ctx)
	require.True(t, handled)
	require.NoError(t, err)
	published, err := s.Version(ctx, visio.DiagramID, visio.ID)
	require.NoError(t, err)
	require.Equal(t, Ready, published.Status)
	detail, err := s.Get(ctx, visio.DiagramID, 1)
	require.NoError(t, err)
	require.Equal(t, newer.ID, detail.CurrentVersionID)
}
