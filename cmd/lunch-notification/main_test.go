package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/googleapi"

	"github.com/orfeo42/lunch-notification/internal/config"
	"github.com/orfeo42/lunch-notification/internal/menuapi"
)

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestRun(t *testing.T) {
	t.Run("unknown command returns ErrUnknownCommand", func(t *testing.T) {
		err := run(context.Background(), []string{"bogus"})
		require.ErrorIs(t, err, ErrUnknownCommand)
	})

	t.Run("run-once with missing credentials file returns not-exist error", func(t *testing.T) {
		t.Setenv("GOOGLE_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "missing.json"))
		err := run(context.Background(), []string{"run-once"})
		require.ErrorIs(t, err, fs.ErrNotExist)
		assert.NotErrorIs(t, err, ErrUnknownCommand)
	})
}

func TestNewPlanSource(t *testing.T) {
	t.Run("unknown source returns ErrUnknownSource", func(t *testing.T) {
		_, err := newPlanSource(context.Background(), config.Config{Source: "nope"})
		require.ErrorIs(t, err, ErrUnknownSource)
	})

	t.Run("menu with empty url returns ErrMissingURL", func(t *testing.T) {
		_, err := newPlanSource(context.Background(), config.Config{Source: "menu"})
		require.ErrorIs(t, err, menuapi.ErrMissingURL)
	})

	t.Run("menu with invalid url returns ErrInvalidURL", func(t *testing.T) {
		_, err := newPlanSource(context.Background(), config.Config{Source: "menu", MenuURL: "menu.test"})
		require.ErrorIs(t, err, menuapi.ErrInvalidURL)
	})

	t.Run("menu without token url returns ErrMissingTokenURL", func(t *testing.T) {
		_, err := newPlanSource(context.Background(), config.Config{Source: "menu", MenuURL: "http://menu.test"})
		require.ErrorIs(t, err, menuapi.ErrMissingTokenURL)
	})

	t.Run("menu without credentials returns ErrMissingCredentials", func(t *testing.T) {
		_, err := newPlanSource(context.Background(), config.Config{
			Source:       "menu",
			MenuURL:      "http://menu.test",
			MenuTokenURL: "http://auth.test/token",
		})
		require.ErrorIs(t, err, menuapi.ErrMissingCredentials)
	})

	t.Run("fully configured menu returns a source", func(t *testing.T) {
		src, err := newPlanSource(context.Background(), config.Config{
			Source:           "menu",
			MenuURL:          "http://menu.test",
			MenuTokenURL:     "http://auth.test/token",
			MenuClientID:     "client",
			MenuClientSecret: "secret",
		})
		require.NoError(t, err)
		assert.NotNil(t, src)
	})
}

func TestNewTaskWriter(t *testing.T) {
	t.Run("unknown tasks backend returns ErrUnknownTasks", func(t *testing.T) {
		_, err := newTaskWriter(context.Background(), config.Config{Tasks: "nope"}, http.DefaultClient)
		require.ErrorIs(t, err, ErrUnknownTasks)
	})
}

func TestLogRunError(t *testing.T) {
	t.Run("google 5xx logs warning", func(t *testing.T) {
		buf := captureLogs(t)
		logRunError(context.Background(), fmt.Errorf("wrap: %w", &googleapi.Error{Code: 503}))
		assert.Contains(t, buf.String(), `"level":"WARN"`)
		assert.Contains(t, buf.String(), "run failed upstream")
	})

	t.Run("google 403 logs error", func(t *testing.T) {
		buf := captureLogs(t)
		logRunError(context.Background(), fmt.Errorf("wrap: %w", &googleapi.Error{Code: 403}))
		assert.Contains(t, buf.String(), `"level":"ERROR"`)
		assert.Contains(t, buf.String(), "run failed")
	})

	t.Run("menu 503 logs warning with status", func(t *testing.T) {
		buf := captureLogs(t)
		logRunError(context.Background(), fmt.Errorf("wrap: %w", &menuapi.StatusError{Code: http.StatusServiceUnavailable}))
		assert.Contains(t, buf.String(), `"level":"WARN"`)
		assert.Contains(t, buf.String(), "run failed upstream")
		assert.Contains(t, buf.String(), fmt.Sprintf(`"status":%d`, http.StatusServiceUnavailable))
	})

	t.Run("menu 401 logs error with status", func(t *testing.T) {
		buf := captureLogs(t)
		logRunError(context.Background(), fmt.Errorf("wrap: %w", &menuapi.StatusError{Code: http.StatusUnauthorized}))
		assert.Contains(t, buf.String(), `"level":"ERROR"`)
		assert.Contains(t, buf.String(), "run failed")
		assert.Contains(t, buf.String(), fmt.Sprintf(`"status":%d`, http.StatusUnauthorized))
	})

	t.Run("url error logs warning", func(t *testing.T) {
		buf := captureLogs(t)
		logRunError(context.Background(), &url.Error{Op: "Get", URL: "http://x", Err: errors.New("boom")})
		assert.Contains(t, buf.String(), `"level":"WARN"`)
	})

	t.Run("deadline exceeded logs warning", func(t *testing.T) {
		buf := captureLogs(t)
		logRunError(context.Background(), fmt.Errorf("wrap: %w", context.DeadlineExceeded))
		assert.Contains(t, buf.String(), `"level":"WARN"`)
	})

	t.Run("menu transport failure logs warning", func(t *testing.T) {
		buf := captureLogs(t)
		logRunError(context.Background(), fmt.Errorf("wrap: %w: %w", menuapi.ErrTransport, io.ErrUnexpectedEOF))
		assert.Contains(t, buf.String(), `"level":"WARN"`)
		assert.Contains(t, buf.String(), "run failed upstream")
	})

	t.Run("other error logs error", func(t *testing.T) {
		buf := captureLogs(t)
		logRunError(context.Background(), errors.New("boom"))
		assert.Contains(t, buf.String(), `"level":"ERROR"`)
	})
}
