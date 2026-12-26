//go:build e2e

// Package e2e prueba el binario real sobre los proyectos de fixtures/.
//
//	go test -tags e2e ./test/e2e
package e2e

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "jrun-bin")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "jrun")
	if out, err := exec.Command("go", "build", "-o", bin, "../..").CombinedOutput(); err != nil {
		fmt.Println(string(out))
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

type env struct {
	t    *testing.T
	dir  string
	home string
	vars []string
}

// setup copia un fixture y le da un JRUN_HOME propio, para que cada prueba tenga su daemon.
func setup(t *testing.T, fixture string) *env {
	t.Helper()
	t.Parallel()
	// Ruta corta: los sockets Unix tienen un límite de longitud.
	base, err := os.MkdirTemp("", "jr")
	if err != nil {
		t.Fatal(err)
	}
	if base, err = filepath.EvalSymlinks(base); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, dir: filepath.Join(base, "p"), home: filepath.Join(base, "h")}
	t.Cleanup(func() {
		e.jrun("stop")
		_ = os.RemoveAll(base)
	})
	if fixture != "" {
		e.copy(e.dir, fixture)
	} else if err := os.MkdirAll(e.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) copy(to, fixture string) {
	e.t.Helper()
	if err := os.CopyFS(to, os.DirFS(filepath.Join("../../fixtures", fixture))); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) cmd(args ...string) *exec.Cmd {
	c := exec.Command(bin, args...)
	c.Dir = e.dir
	c.Env = append(append(os.Environ(), "JRUN_HOME="+e.home), e.vars...)
	return c
}

// jrun ejecuta un comando y devuelve stdout, stderr y el código de salida.
func (e *env) jrun(args ...string) (string, string, int) {
	c := e.cmd(args...)
	var out, errs bytes.Buffer
	c.Stdout, c.Stderr = &out, &errs
	_ = c.Run()
	return out.String(), errs.String(), c.ProcessState.ExitCode()
}

func (e *env) ok(args ...string) (string, string) {
	e.t.Helper()
	out, errs, code := e.jrun(args...)
	if code != 0 {
		e.t.Fatalf("jrun %v: código %d\n%s%s", args, code, out, errs)
	}
	return out, errs
}

func (e *env) write(file, text string) {
	e.t.Helper()
	p := filepath.Join(e.dir, file)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) replace(file, old, new string) {
	e.t.Helper()
	data, err := os.ReadFile(filepath.Join(e.dir, file))
	if err != nil {
		e.t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		e.t.Fatalf("%s no contiene %q", file, old)
	}
	e.write(file, strings.Replace(string(data), old, new, 1))
}

func TestSimple(t *testing.T) {
	e := setup(t, "simple")
	if out, _ := e.ok("run"); out != "Hola, mundo\n" {
		t.Fatalf("salida %q", out)
	}
	e.replace("src/demo/Greeter.java", "Hola", "Buenas")
	if out, errs := e.ok("run", "--", "Ana"); out != "Buenas, Ana\n" || !strings.Contains(errs, "1 archivo,") {
		t.Fatalf("salida %q %q", out, errs)
	}

	e.replace("src/demo/Greeter.java", "return", "retorna")
	if out, errs, code := e.jrun("run"); code != 1 || out != "" || !strings.Contains(errs, "src/demo/Greeter.java:5: ") {
		t.Fatalf("error de compilación: %d %q %q", code, out, errs)
	}

	e.write("src/demo/Exit.java", `package demo; public class Exit { public static void main(String[] a) throws Exception {
		System.exit(System.in.read() - '0'); } }`)
	e.replace("src/demo/Greeter.java", "retorna", "return")
	if _, errs, code := e.jrun("run"); code != 1 || !strings.Contains(errs, "demo.Exit, demo.Main") {
		t.Fatalf("debería pedir --main: %d %q", code, errs)
	}
	c := e.cmd("run", "--main", "demo.Exit")
	c.Stdin = strings.NewReader("7")
	if _ = c.Run(); c.ProcessState.ExitCode() != 7 {
		t.Fatalf("stdin o código de salida: %d", c.ProcessState.ExitCode())
	}
}

func TestLooseFile(t *testing.T) {
	e := setup(t, "")
	e.write("A.java", `class A { public static void main(String[] a) { System.out.println(B.x() + a.length); } }`)
	e.write("B.java", `class B { static String x() { return "b1:"; } }`)
	e.write("Rota.java", `class Rota { no compila }`)
	if out, _ := e.ok("run", "A.java", "uno", "dos"); out != "b1:2\n" {
		t.Fatalf("salida %q", out)
	}
	e.replace("B.java", "b1", "b2")
	if out, _ := e.ok("run", "A.java"); out != "b2:0\n" {
		t.Fatalf("salida %q", out)
	}
	if _, err := os.Stat(filepath.Join(e.dir, ".jrun")); err == nil {
		t.Error("ejecutar un archivo suelto no debe crear .jrun junto a él")
	}
}

type server struct {
	*env
	cmd  *exec.Cmd
	port int
	mu   sync.Mutex
	log  bytes.Buffer
}

func (s *server) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.log.Write(b)
}

func (s *server) output() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.log.String()
}

func (e *env) serve(port int, args ...string) *server {
	e.t.Helper()
	s := &server{env: e, port: port, cmd: e.cmd(args...)}
	s.cmd.Stdout, s.cmd.Stderr = s, s
	if err := s.cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		if s.cmd.ProcessState == nil {
			s.stop()
		}
		if e.t.Failed() {
			e.t.Logf("salida:\n%s", s.output())
		}
	})
	return s
}

func (s *server) get(path string) string {
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d%s", s.port, path))
	if err != nil {
		return "error: " + err.Error()
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

// until espera a que path contenga want y devuelve el PID de la app en ese momento.
func (s *server) until(path, want string) string {
	s.t.Helper()
	limit := time.Now().Add(60 * time.Second)
	got := ""
	for time.Now().Before(limit) {
		if got = s.get(path); strings.Contains(got, want) {
			return s.get("/pid")
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.t.Fatalf("%s = %q, se esperaba %q", path, got, want)
	return ""
}

func (s *server) waitLog(want string) {
	s.t.Helper()
	for i := 0; i < 1500; i++ {
		if strings.Contains(s.output(), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.t.Fatalf("la salida no contiene %q", want)
}

func (s *server) stop() {
	_ = s.cmd.Process.Signal(syscall.SIGINT)
	_ = s.cmd.Wait()
}

func alive(pid string) bool {
	return exec.Command("kill", "-0", strings.TrimSpace(pid)).Run() == nil
}

func TestGradleDev(t *testing.T) {
	testDev(t, "gradle-spring", 18080, func(s *server) {
		s.replace("app/build.gradle", "1.2.3", "9.9.9")
		s.until("/hello?name=x", "v9.9.9")
		s.replace("app/src/main/resources/application.properties", "${appVersion}", "${appVersion}-b")
	}, "v9.9.9-b")
}

func TestMavenDev(t *testing.T) {
	testDev(t, "maven-spring", 18081, func(s *server) {
		s.replace("app/src/main/resources/application.yml", "@project.version@", "\"@project.version@-b\"")
	}, "v4.5.6-b")
}

func testDev(t *testing.T, fixture string, port int, filtered func(*server), filteredWant string) {
	e := setup(t, fixture)
	s := e.serve(port, "dev")
	pid := s.until("/hello?name=x", "hola x v")
	controller := "app/src/main/java/demo/app/HelloController.java"

	start := time.Now()
	step := func(what string) { t.Logf("%5.1fs %s", time.Since(start).Seconds(), what) }
	same := func(what, path, want string) {
		t.Helper()
		defer step(what)
		if now := s.until(path, want); now != pid {
			t.Errorf("%s: debía mantener el proceso", what)
			pid = now
		}
	}
	restarted := func(what, path, want string) {
		t.Helper()
		defer step(what)
		now := s.until(path, want)
		if now == pid {
			t.Errorf("%s: debía reiniciar", what)
		}
		pid = now
	}

	s.replace(controller, `"hola "`, `"buenas "`)
	same("cuerpo de método", "/hello?name=x", "buenas x")

	s.replace("app/src/main/resources/static/index.html", "uno", "dos")
	same("recurso estático", "/index.html", "dos")

	s.replace(controller, `"buenas "`, `buenas `)
	s.waitLog("no compila")
	same("error de compilación", "/hello?name=x", "buenas x")
	s.replace(controller, `buenas  + name`, `"corregido " + name`)
	same("error corregido", "/hello?name=x", "corregido x")

	s.replace("core/src/main/java/demo/core/Limits.java", "MAX = 10", "MAX = 20")
	// javac copia la constante en el método que la usa, así que basta con redefinirlo.
	same("constante de otro módulo", "/hello?name=x", "max=20")

	s.replace(controller, `@GetMapping("/hello")`, `@GetMapping("/hola")`)
	restarted("anotación", "/hola?name=x", "corregido x")
	s.replace(controller, `@GetMapping("/hola")`, `@GetMapping("/hello")`)
	restarted("anotación de vuelta", "/hello?name=x", "corregido x")

	// Lombok y MapStruct: el campo nuevo debe atravesar getters, setters y el mapper generado.
	s.replace("core/src/main/java/demo/core/Person.java", "private int age;", "private int age;\n    private String city = \"Cali\";")
	s.replace("app/src/main/java/demo/app/PersonDto.java", "private int age;", "private int age;\n    private String city;")
	s.replace(controller, `new Person("Ana", 30)`, `new Person("Ana", 30, "Lima")`)
	s.until("/person", `"city":"Lima"`)

	filtered(s)
	s.until("/hello?name=x", filteredWant)

	if _, _, code := e.jrun("reload"); code != 0 {
		t.Errorf("jrun reload devolvió %d", code)
	}
	pid = s.until("/hello?name=x", "corregido x")

	step("recursos filtrados y reload")
	e.matchesClean(fixture)
	step("comparación con compilación limpia")

	s.stop()
	if alive(pid) {
		t.Errorf("la app %s sigue viva después de Ctrl+C", pid)
	}

	step("Ctrl+C")
	// Al salir se crea el archivo CDS en segundo plano y la siguiente ejecución lo usa.
	for i := 0; ; i++ {
		if m, _ := filepath.Glob(filepath.Join(e.home, "cds", "*.jsa")); len(m) > 0 {
			break
		} else if i > 600 {
			t.Fatal("no se creó el archivo CDS")
		}
		time.Sleep(50 * time.Millisecond)
	}
	step("archivo CDS")
	if out, _ := e.ok("run", "--dry-run"); !strings.Contains(out, "-XX:SharedArchiveFile=") {
		t.Errorf("el lanzamiento no usa CDS: %s", out)
	}
	r := e.serve(port, "run")
	r.until("/hello?name=x", "corregido x")
	r.stop()
}

// matchesClean compara las salidas incrementales con las de una copia compilada desde cero.
func (e *env) matchesClean(fixture string) {
	e.t.Helper()
	copyDir := e.dir + "2"
	_ = os.RemoveAll(copyDir)
	if err := os.CopyFS(copyDir, os.DirFS(e.dir)); err != nil {
		e.t.Fatal(err)
	}
	for _, d := range []string{".jrun", "build", "app/build", "core/build", "app/target", "core/target"} {
		_ = os.RemoveAll(filepath.Join(copyDir, d))
	}
	c := e.cmd("build")
	c.Dir = copyDir
	if out, err := c.CombinedOutput(); err != nil {
		e.t.Fatalf("copia limpia: %s", out)
	}
	date := regexp.MustCompile(`date = "[^"]*"`)
	read := func(root string) map[string]string {
		files := map[string]string{}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && (strings.Contains(p, "/target/classes/") || strings.Contains(p, "/target/generated-sources/")) {
				b, _ := os.ReadFile(p)
				rel, _ := filepath.Rel(root, p)
				// MapStruct escribe la hora de generación.
				files[rel] = date.ReplaceAllString(string(b), "")
			}
			return nil
		})
		return files
	}
	got, want := read(e.dir), read(copyDir)
	for f := range want {
		if strings.HasSuffix(f, "MapperImpl.class") {
			continue // La misma fecha, dentro de una anotación del bytecode.
		}
		if got[f] != want[f] {
			e.t.Errorf("%s difiere de una compilación limpia", f)
		}
	}
	if len(got) != len(want) || len(want) == 0 {
		e.t.Errorf("%d archivos incrementales, %d limpios", len(got), len(want))
	}
}

func TestDaemonSharedAndRecovered(t *testing.T) {
	e := setup(t, "simple")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if out, errs, code := e.jrun("run"); code != 0 || out != "Hola, mundo\n" {
				t.Errorf("cliente simultáneo: %d %q %q", code, out, errs)
			}
		}()
	}
	wg.Wait()
	status, _ := e.ok("status")
	pids := regexp.MustCompile(`(?m)^daemon (\d+)`).FindAllStringSubmatch(status, -1)
	if len(pids) != 1 {
		t.Fatalf("se esperaba un daemon:\n%s", status)
	}

	e.write("src/demo/Main.java", loop)
	s := e.serve(0, "dev")
	s.waitLog("Hola, x")
	if err := exec.Command("kill", "-9", pids[0][1]).Run(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	s.replace("src/demo/Greeter.java", "Hola", "Tras caída")
	s.waitLog("Tras caída, x")
	s.replace("src/demo/Greeter.java", "Tras caída", "Otra vez")
	s.waitLog("Otra vez, x")
	// La app puede imprimir antes de que jrun informe.
	s.waitLog("hot swap: 1 clase")
}

func TestProjectAsksForNewerJDK(t *testing.T) {
	jdks := map[string]string{}
	home, _ := os.UserHomeDir()
	for _, v := range []string{"17", "25"} {
		if v2 := os.Getenv("JAVA_HOME_"+v+"_X64") + os.Getenv("JAVA_HOME_"+v+"_arm64"); v2 != "" {
			jdks[v] = v2
		} else {
			jdks[v] = filepath.Join(home, ".jdks", "temurin-"+v)
		}
		if _, err := os.Stat(jdks[v]); err != nil {
			t.Skipf("falta el JDK %s", v)
		}
	}
	e := setup(t, "")
	e.vars = []string{"JAVA_HOME=" + jdks["17"]}
	e.write("settings.gradle", "")
	e.write("build.gradle", "plugins { id 'application' }\njava { toolchain { languageVersion = JavaLanguageVersion.of(25) } }\n")
	e.write("gradle.properties", "org.gradle.java.installations.paths="+jdks["25"]+"\n")
	e.write("src/main/java/M.java", `public class M { public static void main(String[] a) { System.out.println(Runtime.version().feature()); } }`)
	for range 2 {
		if out, errs := e.ok("run"); out != "25\n" {
			t.Fatalf("salida %q %q", out, errs)
		}
	}
}

const loop = `package demo; public class Main {
	public static void main(String[] a) throws Exception { while (true) { System.out.println(new Greeter().greet("x")); Thread.sleep(50); } } }`

// testLoop ejecuta un cambio de cuerpo y otro de estructura con el JDK indicado en una variable de entorno.
func testLoop(t *testing.T, variable, structural string) {
	home := os.Getenv(variable)
	if home == "" {
		t.Skipf("define %s para esta prueba", variable)
	}
	e := setup(t, "simple")
	e.vars = []string{"JAVA_HOME=" + home}
	e.write("src/demo/Main.java", loop)
	s := e.serve(0, "dev")
	s.waitLog("Hola, x")
	s.replace("src/demo/Greeter.java", "Hola", "Buenas")
	s.waitLog("Buenas, x")
	s.waitLog("hot swap: 1 clase")
	s.replace("src/demo/Greeter.java", `return "Buenas, " + name;
    }`, `return extra() + name;
    }

    private String extra() {
        return "Estructura, ";
    }`)
	s.waitLog("Estructura, x")
	if structural == "" {
		if strings.Contains(s.output(), "reinicio") {
			t.Error("JetBrains Runtime debía aplicar el cambio sin reiniciar")
		}
	} else if !strings.Contains(s.output(), structural) {
		t.Errorf("se esperaba %q", structural)
	}
}

func TestJava8Project(t *testing.T) {
	testLoop(t, "JRUN_TEST_JDK8", "reinicio: cambió la estructura de Greeter")
}

func TestJetBrainsRuntime(t *testing.T) { testLoop(t, "JRUN_TEST_JBR", "") }

func TestReloadOnDemand(t *testing.T) {
	e := setup(t, "simple")
	e.write("src/demo/Main.java", loop)
	if _, errs, code := e.jrun("reload"); code != 1 || !strings.Contains(errs, "no hay ningún") {
		t.Errorf("sin dev activo: %d %q", code, errs)
	}
	s := e.serve(0, "dev", "--no-watch")
	s.waitLog("Hola, x")
	s.replace("src/demo/Greeter.java", "Hola", "Buenas")
	time.Sleep(400 * time.Millisecond)
	if strings.Contains(s.output(), "Buenas") {
		t.Fatal("--no-watch no debe recargar al guardar")
	}
	if _, errs := e.ok("reload"); !strings.Contains(errs, "hot swap: 1 clase") {
		t.Errorf("reload: %q", errs)
	}
	s.waitLog("Buenas, x")
	s.replace("src/demo/Greeter.java", "return", "retorna")
	if _, errs, code := e.jrun("reload"); code != 1 || !strings.Contains(errs, "no compila") {
		t.Errorf("reload con error: %d %q", code, errs)
	}
}

func TestUnsupportedLanguage(t *testing.T) {
	e := setup(t, "")
	e.write("settings.gradle", "")
	e.write("build.gradle", "plugins { id 'application' }")
	e.write("src/main/java/M.java", "public class M { public static void main(String[] a) { } }")
	e.write("src/main/kotlin/K.kt", "class K")
	if _, errs, code := e.jrun("run"); code != 1 || !strings.Contains(errs, "kotlin") {
		t.Errorf("%d %q", code, errs)
	}
}

// TestTargetSharedWithMaven alterna jrun y Maven sobre la misma carpeta target.
func TestTargetSharedWithMaven(t *testing.T) {
	e := setup(t, "maven-spring")
	mvn := func(args ...string) {
		t.Helper()
		c := exec.Command("mvn", append([]string{"-q", "-B"}, args...)...)
		c.Dir = e.dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("mvn %v: %s", args, out)
		}
	}
	exists := func(file string, want bool) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(e.dir, file)); (err == nil) != want {
			t.Errorf("%s: existe=%v, se esperaba %v", file, err == nil, want)
		}
	}
	e.ok("build")
	exists("app/target/classes/demo/app/PersonMapperImpl.class", true)
	exists("app/target/classes/application.yml", true)
	exists("app/target/generated-sources/annotations/demo/app/PersonMapperImpl.java", true)

	// Maven compila otra versión, con una clase que después desaparece.
	e.write("app/src/main/java/demo/app/Temporal.java", "package demo.app; class Temporal { }")
	mvn("compile")
	exists("app/target/classes/demo/app/Temporal.class", true)
	if err := os.Remove(filepath.Join(e.dir, "app/src/main/java/demo/app/Temporal.java")); err != nil {
		t.Fatal(err)
	}
	e.ok("build")
	exists("app/target/classes/demo/app/Temporal.class", false)
	e.matchesClean("maven-spring")

	mvn("clean")
	e.ok("build")
	e.matchesClean("maven-spring")

	// Y Maven debe poder empaquetar lo que dejó jrun.
	mvn("package", "-DskipTests")
	exists("app/target/app-4.5.6.jar", true)
	e.ok("clean")
	exists("app/target/app-4.5.6.jar", true)
	exists("app/target/classes/demo/app/App.class", false)
	exists("app/target/generated-sources/annotations", false)
}

func TestTargetIsHiddenFromGit(t *testing.T) {
	e := setup(t, "simple")
	if out, err := exec.Command("git", "init", "-q", e.dir).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	e.ok("build")
	c := exec.Command("git", "status", "--short", "-uall")
	c.Dir = e.dir
	out, _ := c.Output()
	if s := string(out); strings.Contains(s, "target") || strings.Contains(s, ".jrun") || !strings.Contains(s, "Main.java") {
		t.Errorf("git ve:\n%s", s)
	}

	e.ok("clean")
	entries, _ := os.ReadDir(e.dir)
	if len(entries) != 2 { // .git y src
		t.Errorf("clean dejó restos: %v", entries)
	}
}
