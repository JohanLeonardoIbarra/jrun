package jdk

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func archive(t *testing.T, extra ...tar.Header) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	add := func(h tar.Header, data string) {
		h.Size = int64(len(data))
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	add(tar.Header{Name: "jdk-21/", Typeflag: tar.TypeDir, Mode: 0o755}, "")
	add(tar.Header{Name: "jdk-21/release", Typeflag: tar.TypeReg, Mode: 0o444}, "JAVA_VERSION=\"21.0.5\"\n")
	add(tar.Header{Name: "jdk-21/bin/javac", Typeflag: tar.TypeReg, Mode: 0o755}, "x")
	add(tar.Header{Name: "jdk-21/enlace", Typeflag: tar.TypeSymlink, Linkname: "bin/javac"}, "")
	for _, h := range extra {
		add(h, "")
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func serve(t *testing.T, data []byte, checksum string) {
	t.Helper()
	var s *httptest.Server
	s = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/jdk.tgz":
			_, _ = w.Write(data)
		case strings.HasSuffix(r.URL.Path, "available_releases"):
			fmt.Fprint(w, `{"most_recent_lts":25}`)
		case strings.Contains(r.URL.Path, "/latest/21/"):
			fmt.Fprintf(w, `[{"release_name":"jdk-21.0.5+11","binary":{"package":{"link":"%s/jdk.tgz","checksum":"%s","size":1}}}]`, s.URL, checksum)
		default:
			fmt.Fprint(w, `[]`)
		}
	}))
	old := adoptium
	adoptium = s.URL
	t.Cleanup(func() { adoptium = old; s.Close() })
	t.Setenv("HOME", t.TempDir())
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func quiet(string, ...any) {}

func leftovers(t *testing.T) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), ".jdks", ".*"))
	return m
}

func TestInstall(t *testing.T) {
	data := archive(t)
	serve(t, data, sum(data))
	ctx := context.Background()
	if v, err := LatestLTS(ctx); v != 25 || err != nil {
		t.Errorf("LatestLTS = %d, %v", v, err)
	}
	for range 2 {
		j, err := Install(ctx, 21, quiet)
		if err != nil || j.Version != 21 || filepath.Base(j.Home) != "temurin-21.0.5_11" {
			t.Fatalf("Install = %+v, %v", j, err)
		}
	}
	if _, err := Install(ctx, 99, quiet); err == nil {
		t.Error("una versión inexistente debe fallar")
	}
	if l := leftovers(t); len(l) > 0 {
		t.Errorf("quedaron temporales: %v", l)
	}
}

func TestInstallRejects(t *testing.T) {
	good := archive(t)
	escape := archive(t, tar.Header{Name: "jdk-21/../../../fuera", Typeflag: tar.TypeReg, Mode: 0o644})
	for name, c := range map[string]struct {
		data []byte
		sum  string
	}{"checksum": {good, sum([]byte("otro"))}, "ruta fuera del JDK": {escape, sum(escape)}} {
		t.Run(name, func(t *testing.T) {
			serve(t, c.data, c.sum)
			if j, err := Install(context.Background(), 21, quiet); err == nil {
				t.Errorf("debía fallar: %+v", j)
			}
			if m, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), ".jdks", "*")); len(m) > 0 {
				t.Errorf("no debía instalar nada: %v", m)
			}
			if l := leftovers(t); len(l) > 0 {
				t.Errorf("quedaron temporales: %v", l)
			}
		})
	}
}
