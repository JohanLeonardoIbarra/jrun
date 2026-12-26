---
name: jrun
description: Compiles, runs and hot-reloads Java and Spring Boot projects (Gradle, Maven, multi-module, Lombok, MapStruct, or plain .java files) through a warm background daemon. Use when starting, reloading, compiling or diagnosing Java applications from the command line on Linux, WSL or macOS.
---

# jrun

Replaces `gradle bootRun`, `mvn spring-boot:run` and `javac` for local development. A daemon keeps javac and the project
state in memory. jrun writes its messages to stderr in Spanish; stdout belongs to the app. The exit code is the app's.

## Workflow for agents

1. Check that the code compiles. This is the fastest feedback loop; prefer it after every edit:
   ```bash
   jrun build -C /path/to/project
   ```
   Exit code 1 means compile errors, printed as `file:line: message`.

2. Run a program that ends by itself:
   ```bash
   jrun run -C /path/to/project -- arg1 arg2
   jrun run path/to/File.java
   ```

3. For servers, start `dev` in the background once and trigger reloads explicitly:
   ```bash
   jrun dev -C /path/to/project --no-watch      # background process
   jrun reload -C /path/to/project              # after each set of edits
   ```
   `reload` waits for the result and prints `hot swap: N clases`, `recursos actualizados`, `reinicio: <reason>`,
   `sin cambios` or `no compila` (exit code 1; the app keeps running the previous version, and the errors are in the
   output of `jrun dev`). After a restart, poll the app until it answers.

## When something fails

- `hay varios módulos ejecutables` / `hay varias clases con main`: pass `--module` or `--main` with a listed value.
- No JDK, or the wrong one: `jrun doctor`, then `jrun jdk install [21]` (downloads Temurin into `~/.jdks`).
- Gradle or Maven fails: the last lines are shown; use `-v` for all of them.
- Classes go to `target/classes` of each module (also for Gradle); jrun state lives in `.jrun/`.
- The result looks stale: `jrun build --refresh` re-imports the project and recompiles everything.
- `internal error`/`error interno del daemon`: details are in `~/.jrun/d/*.log`; `jrun stop` starts fresh.

## Reference

Commands: `run`, `dev`, `reload`, `build`, `status`, `stop`, `doctor`, `jdk list`, `jdk install`, `clean`.

Flags: `-C <dir>`, `-v`, `--module`, `--main`, `--jvm-arg` (repeatable), `--debug[=port]`, `--refresh`,
`--dry-run` (run), `--no-watch` (dev).

Spring profile or port: `jrun dev -- --spring.profiles.active=dev --server.port=8081`.

Not supported: Kotlin, Groovy, Scala, running tests, native Windows.
