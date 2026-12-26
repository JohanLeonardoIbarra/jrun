package project

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestClean(t *testing.T) {
	root := t.TempDir()
	p := func(s string) string { return filepath.Join(root, filepath.FromSlash(s)) }
	model, _ := json.Marshal(map[string]any{"modules": []any{
		map[string]string{"id": ":", "dir": root},
		map[string]string{"id": ":app", "dir": p("app")},
	}})
	write(t, p(".jrun/model.json"), string(model))
	write(t, p(".jrun/modules/root/state.json"), `{"outputs":{"a/A.class":"","../../fuera.txt":""},"genSources":{"a/G.java":["x"]}}`)
	write(t, p(".jrun/modules/_app/state.json"), `{"outputs":{"B.class":""}}`)
	write(t, p("fuera.txt"), "")
	write(t, p("target/.gitignore"), "*\n")
	write(t, p("target/classes/a/A.class"), "")
	write(t, p("target/generated-sources/annotations/a/G.java"), "")
	write(t, p("app/target/classes/B.class"), "")
	write(t, p("app/target/classes/ajeno.txt"), "")
	write(t, p("app/target/app.jar"), "")

	n, err := Clean(&Info{Root: root, State: p(".jrun")})
	if err != nil || n != 3 {
		t.Fatalf("Clean = %d, %v", n, err)
	}
	for file, want := range map[string]bool{
		".jrun": false, "target": false, "app/target/classes/B.class": false,
		"fuera.txt": true, "app/target/classes/ajeno.txt": true, "app/target/app.jar": true,
	} {
		if _, err := os.Stat(p(file)); (err == nil) != want {
			t.Errorf("%s: existe=%v", file, err == nil)
		}
	}
	if n, err := Clean(&Info{Root: root, State: p(".jrun")}); n != 0 || err != nil {
		t.Errorf("limpiar dos veces: %d %v", n, err)
	}
}
