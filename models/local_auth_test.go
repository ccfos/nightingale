package models

import (
	"context"
	"testing"

	ctxpkg "github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/stretchr/testify/require"
)

func TestWaitingForLocalAuthRespectsDisconnectedRequest(t *testing.T) {
	c := pipelineContext(t, &Configs{})
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- localAuthTransaction(c, func(*ctxpkg.Context) error {
			close(started)
			<-release
			return nil
		})
	}()
	<-started
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	err := localAuthTransaction(c.WithContext(cancelled), func(*ctxpkg.Context) error {
		t.Error("cancelled request acquired the transaction")
		return nil
	})
	close(release)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, <-done)
}
