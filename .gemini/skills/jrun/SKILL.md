---
name: jrun
description: Fast terminal runner and watcher for Java and Spring Boot projects (Gradle and Maven) with SDKMAN! integration. Use when starting, watching, diagnosing, or configuring Java/Spring Boot applications from the command line without Gradle/Maven startup overhead.
---

# jrun — Fast Java & Spring Boot CLI Runner

`jrun` brings IntelliJ-like fast startup and incremental compilation to the terminal for Gradle and Maven projects, while managing JDK, Gradle, and Maven versions through SDKMAN!.

## Binary Location
- Built binary: `/Users/johan/Code/gradle-tools/jrun` (or `jrun` if installed in `$PATH` via `go install .` inside `/Users/johan/Code/gradle-tools`).
- Source repository: `/Users/johan/Code/gradle-tools`.

---

## Core Workflow for AI Agents

1. **Diagnose Project & Toolchains First (when unfamiliar with a repo)**
   ```bash
   jrun doctor -C /path/to/project
   ```
   Reports SDKMAN! status, installed `java`/`gradle`/`maven` candidates, system `PATH` binaries, detected build system (`gradle` or `maven`), wrapper (`gradlew`/`mvnw`), and `.sdkmanrc` resolution.

2. **Verify Launch Command Without Starting the Server (`--dry-run`)**
   ```bash
   jrun run -C /path/to/project --dry-run -v
   ```
   - Cold cache: runs Gradle (`classes _jrunResolve`) or Maven (`compile dependency:build-classpath`) once and stores state in `<project>/.jrun/cache.json`.
   - Warm cache: skips Gradle/Maven completely and prints the exact `java @.jrun/run.argfile -XX:TieredStopAtLevel=1 <MainClass>` command in milliseconds.

3. **Run the Application**
   ```bash
   jrun run -C /path/to/project
   ```
   - Automatically performs incremental compilation on cache hit (direct `javac` + resource sync, or delegates to Gradle/Maven daemon if Lombok, MapStruct, or QueryDSL are detected in the classpath).
   - Launches `java` directly with `-XX:TieredStopAtLevel=1` for fast startup.
   - Note: Spring Boot web apps run as long-lived foreground processes until `SIGINT`/`SIGTERM`.

4. **Watch Mode (Auto-Compile & Restart on Save)**
   ```bash
   jrun watch -C /path/to/project
   ```
   Monitors `src/main`, `gradle/`, and root build files (`build.gradle*`, `pom.xml`, `.sdkmanrc`) with a 250ms debounce, compiles incrementally, and restarts the JVM.

---

## Common Patterns

### Custom `application.yml` / Spring Profiles
Pass Spring Boot arguments after `--` (or via `--jvm-arg`):
```bash
# Use an external application.yml
jrun run -C /path/to/project -- --spring.config.location=file:/path/to/application.yml

# Merge/override with an external application.yml
jrun run -C /path/to/project -- --spring.config.additional-location=file:/path/to/application.yml

# Activate a Spring profile or custom port
jrun run -C /path/to/project -- --spring.profiles.active=dev --server.port=8081
```

### SDKMAN! Version Management
```bash
# List installed SDKMAN! candidates
jrun sdk list
jrun sdk list java

# Print resolved JAVA_HOME, GRADLE_HOME, MAVEN_HOME, PATH for a project
jrun sdk env -C /path/to/project

# Install a missing tool version via SDKMAN!
jrun sdk install java 21.0.5-tem

# Auto-install versions declared in .sdkmanrc when running
jrun run -C /path/to/project --auto-install
```

### Cache & Troubleshooting
```bash
# Force re-resolving classpath and main class (e.g. after external dependency changes)
jrun run -C /path/to/project --refresh

# Clear .jrun/ cache directory
jrun clean -C /path/to/project
```

---

## Command & Flag Reference

| Command | Purpose |
| :--- | :--- |
| `jrun doctor` | Inspect SDKMAN!, installed candidates, `PATH` binaries, and project detection |
| `jrun run [-- app-args...]` | Incremental compile (on cache hit) + direct JVM launch |
| `jrun watch [-- app-args...]` | Watch source/resource/build files, recompile, and restart JVM |
| `jrun sdk list [java\|gradle\|maven]` | List installed SDKMAN! candidates |
| `jrun sdk env` | Print resolved `JAVA_HOME`, `GRADLE_HOME`, `MAVEN_HOME`, `PATH` |
| `jrun sdk install <tool> <version>` | Install a candidate via `sdkman-init.sh` |
| `jrun clean` | Remove `<project>/.jrun/` cache directory |

### Key Flags
- Global: `-C, --dir <path>` (project directory, default `.`), `-v, --verbose`
- `run` & `watch`: `--refresh`, `--no-fast-startup`, `--main <fqcn>`, `--jvm-arg <arg>` (repeatable), `--auto-install`
- `run` only: `--dry-run`, `--compile` (force build tool compile on cache hit)
- `watch` only: `--force-build-tool` (always use Gradle/Maven instead of direct `javac`)
