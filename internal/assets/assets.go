// Package assets lleva dentro del binario los JAR del daemon, el agente y la extensión de Maven.
package assets

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed all:jars
var jars embed.FS

var names = []string{"agent.jar", "daemon.jar", "maven-ext.jar"}

// Extract deja los JAR en <home>/lib/<id> y devuelve la carpeta y el id, que depende de su contenido.
func Extract(home string) (dir, id string, err error) {
	h := sha256.New()
	data := map[string][]byte{}
	for _, n := range names {
		b, err := jars.ReadFile("jars/" + n)
		if errors.Is(err, fs.ErrNotExist) {
			return "", "", fmt.Errorf("este binario se compiló sin %s; usa scripts/build.sh", n)
		} else if err != nil {
			return "", "", err
		}
		h.Write(b)
		data[n] = b
	}
	id = hex.EncodeToString(h.Sum(nil))[:12]
	dir = filepath.Join(home, "lib", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	for n, b := range data {
		dest := filepath.Join(dir, n)
		if st, err := os.Stat(dest); err == nil && st.Size() == int64(len(b)) {
			continue
		}
		tmp, err := os.CreateTemp(dir, n)
		if err != nil {
			return "", "", err
		}
		_, werr := tmp.Write(b)
		if err := errors.Join(werr, tmp.Close(), os.Rename(tmp.Name(), dest)); err != nil {
			return "", "", err
		}
	}
	return dir, id, nil
}
