package jdk

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var adoptium = "https://api.adoptium.net"

// LatestLTS pregunta a Adoptium cuál es la última versión LTS.
func LatestLTS(ctx context.Context) (int, error) {
	var info struct {
		LTS int `json:"most_recent_lts"`
	}
	if err := getJSON(ctx, adoptium+"/v3/info/available_releases", &info); err != nil {
		return 0, err
	}
	if info.LTS == 0 {
		return 0, errors.New("Adoptium no indicó la última versión LTS")
	}
	return info.LTS, nil
}

// Install descarga Eclipse Temurin en ~/.jdks, comprueba su SHA-256 y lo descomprime.
func Install(ctx context.Context, version int, log func(string, ...any)) (JDK, error) {
	arch, ok := map[string]string{"amd64": "x64", "arm64": "aarch64"}[runtime.GOARCH]
	system, ok2 := map[string]string{"linux": "linux", "darwin": "mac"}[runtime.GOOS]
	if !ok || !ok2 {
		return JDK{}, fmt.Errorf("no hay JDK para %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	var found []struct {
		Release string `json:"release_name"`
		Binary  struct {
			Package struct {
				Link, Checksum string
				Size           int64
			}
		}
	}
	url := fmt.Sprintf("%s/v3/assets/latest/%d/hotspot?os=%s&architecture=%s&image_type=jdk", adoptium, version, system, arch)
	if err := getJSON(ctx, url, &found); err != nil {
		return JDK{}, err
	}
	if len(found) == 0 || len(found[0].Binary.Package.Checksum) != 64 || !filepath.IsLocal(found[0].Release) {
		return JDK{}, fmt.Errorf("Adoptium no tiene Java %d para %s/%s", version, system, arch)
	}
	pkg := found[0].Binary.Package

	home, err := os.UserHomeDir()
	if err != nil {
		return JDK{}, err
	}
	dir := filepath.Join(home, ".jdks")
	dest := filepath.Join(dir, "temurin-"+strings.NewReplacer("jdk-", "", "jdk", "", "+", "_").Replace(found[0].Release))
	if j, ok := Load(javaHome(dest), dir); ok {
		log("Java %s ya está instalado", j.Full)
		return j, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return JDK{}, err
	}
	tmp, err := os.MkdirTemp(dir, ".descarga-")
	if err != nil {
		return JDK{}, err
	}
	defer os.RemoveAll(tmp)

	log("descargando %s (%d MB)...", found[0].Release, pkg.Size>>20)
	archive := filepath.Join(tmp, "jdk.tar.gz")
	if err := download(ctx, pkg.Link, archive, pkg.Checksum); err != nil {
		return JDK{}, err
	}
	out := filepath.Join(tmp, "jdk")
	if err := extract(ctx, archive, out); err != nil {
		return JDK{}, fmt.Errorf("no se pudo descomprimir: %w", err)
	}
	if _, ok := Load(javaHome(out), dir); !ok {
		return JDK{}, errors.New("el paquete descargado no contiene un JDK válido")
	}
	if err := os.Rename(out, dest); err != nil {
		return JDK{}, err
	}
	j, _ := Load(javaHome(dest), dir)
	return j, nil
}

// javaHome tiene en cuenta que en macOS el JDK va dentro de Contents/Home.
func javaHome(dir string) string {
	if h := filepath.Join(dir, "Contents", "Home"); isDir(h) {
		return h
	}
	return dir
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	rep, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if rep.StatusCode != http.StatusOK {
		rep.Body.Close()
		return nil, fmt.Errorf("%s respondió %s", req.URL.Host, rep.Status)
	}
	return rep, nil
}

func getJSON(ctx context.Context, url string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rep, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer rep.Body.Close()
	return json.NewDecoder(rep.Body).Decode(into)
}

func download(ctx context.Context, url, file, checksum string) error {
	rep, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer rep.Body.Close()
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), rep.Body)
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("descarga interrumpida: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, checksum) {
		return fmt.Errorf("la descarga no coincide con su SHA-256 (%s)", got)
	}
	return nil
}

// extract quita la carpeta superior del paquete. os.Root impide escribir fuera de dir.
func extract(ctx context.Context, archive, dir string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for tr := tar.NewReader(gz); ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		_, name, _ := strings.Cut(strings.TrimPrefix(h.Name, "./"), "/")
		name = strings.TrimSuffix(name, "/")
		if name == "" {
			continue
		}
		if h.Typeflag != tar.TypeDir {
			if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				return err
			}
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o755)
		case tar.TypeSymlink:
			err = root.Symlink(h.Linkname, name)
		case tar.TypeReg:
			err = writeFile(root, name, os.FileMode(h.Mode).Perm()|0o200, tr)
		}
		if err != nil {
			return err
		}
	}
}

func writeFile(root *os.Root, name string, mode os.FileMode, r io.Reader) error {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Close())
}
