package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/tango/service/updater"
)

func TestSignedRelease(t *testing.T) {
	pub, key, err := updater.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	_, wrongKey, err := updater.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, version, key string
		want               error
	}{
		{"signed", "1.10.0", key, nil},
		{"forged", "1.10.0", wrongKey, updater.ErrBadSignature},
		{"older", "1.1.0", key, updater.ErrDowngrade},
	} {
		t.Run(tc.name, func(t *testing.T) {
			digest := strings.Repeat("a", 64)
			asset := updater.Asset{Format: updater.FormatApp, TreeSHA256: digest, File: updater.File{
				URL: "ohtty.zip", SHA256: digest, Size: 1,
			}}
			body, err := updater.SignManifest(tc.key, &updater.Manifest{
				App: AppID, Version: tc.version, PubDate: time.Now(),
				Platforms: map[string]updater.Asset{"darwin-arm64": asset},
			})
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
			defer server.Close()
			source := newSource(server.URL, pub, "1.9.0", t.TempDir())
			source.Platform = "darwin-arm64"
			release, err := checkRelease(t.Context(), source)
			if !errors.Is(err, tc.want) {
				t.Fatalf("check: %v, want %v", err, tc.want)
			}
			if tc.want == nil && (release == nil || release.Version != tc.version) {
				t.Fatalf("release = %#v, want %s", release, tc.version)
			}
		})
	}
}

func TestRollbackRelaunchesOldBundle(t *testing.T) {
	ctx := t.Context()
	var installed = "old"
	var started []string
	bad := errors.New("candidate failed to start")
	err := replaceAndStart(ctx, func() error {
		if installed == "old" {
			installed = "new"
		} else {
			installed = "old"
		}
		return nil
	}, func(context.Context) error {
		started = append(started, installed)
		if installed == "new" {
			return bad
		}
		return nil
	}, func() {}, func() error { return nil })
	if !errors.Is(err, bad) || installed != "old" || len(started) != 2 || started[0] != "new" || started[1] != "old" {
		t.Fatalf("rollback: installed %q, started %v, err %v", installed, started, err)
	}
}

func TestCheckScheduleAcrossSleep(t *testing.T) {
	last := time.Unix(100, 0)
	if !checkDue(time.Time{}, last) {
		t.Fatal("startup must check")
	}
	if checkDue(last, last.Add(4*time.Hour-time.Second)) {
		t.Fatal("wake before four hours must not check")
	}
	if !checkDue(last, last.Add(4*time.Hour)) || !checkDue(last, last.Add(8*time.Hour)) {
		t.Fatal("an overdue wake must check immediately")
	}
}
