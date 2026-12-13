package provider

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"testing"
)

func TestBuildEmailMessageInlineImages(t *testing.T) {
	images := []EmailInlineImage{
		{ContentID: "first", Filename: "first.png", ContentType: "image/png", Data: []byte("first image")},
		{ContentID: "second", Filename: "second.jpg", ContentType: "image/jpeg", Data: []byte("second image")},
	}
	for _, tc := range []struct {
		name   string
		images []EmailInlineImage
	}{
		{name: "plain HTML"},
		{name: "one image", images: images[:1]},
		{name: "multiple images", images: images},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := buildEmailMessage("from@example.com", []string{"to@example.com"},
				map[string]interface{}{"subject": "report", "content": "<p>report</p>"}, tc.images)
			var raw bytes.Buffer
			if _, err := message.WriteTo(&raw); err != nil {
				t.Fatal(err)
			}
			received, err := mail.ReadMessage(&raw)
			if err != nil {
				t.Fatal(err)
			}
			mediaType, params, err := mime.ParseMediaType(received.Header.Get("Content-Type"))
			if err != nil {
				t.Fatal(err)
			}
			if len(tc.images) == 0 {
				if mediaType != "text/html" {
					t.Fatalf("got %q, want text/html", mediaType)
				}
				return
			}
			if mediaType != "multipart/related" {
				t.Fatalf("got %q, want multipart/related", mediaType)
			}
			parts := multipart.NewReader(received.Body, params["boundary"])
			html, err := parts.NextPart()
			if err != nil {
				t.Fatal(err)
			}
			if got := html.Header.Get("Content-Type"); got != "text/html; charset=UTF-8" {
				t.Fatalf("unexpected HTML part content type %q", got)
			}
			for _, image := range tc.images {
				part, err := parts.NextPart()
				if err != nil {
					t.Fatal(err)
				}
				if cid := part.Header.Get("Content-ID"); cid != "<"+image.ContentID+">" {
					t.Fatalf("unexpected Content-ID %q", cid)
				}
				if contentType := part.Header.Get("Content-Type"); contentType != image.ContentType {
					t.Fatalf("unexpected image content type %q", contentType)
				}
				data, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
				if err != nil || !bytes.Equal(data, image.Data) {
					t.Fatalf("unexpected image data %q: %v", data, err)
				}
			}
			if _, err := parts.NextPart(); err != io.EOF {
				t.Fatalf("expected end of MIME message, got %v", err)
			}
		})
	}
}
