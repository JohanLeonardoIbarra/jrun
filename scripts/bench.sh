#!/usr/bin/env bash
# Mide jrun sobre fixtures/gradle-spring. Uso: scripts/bench.sh [jrun] [jrun anterior]
set -euo pipefail
JRUN="$(realpath "${1:-dist/jrun}")"
OLD="${2:+$(realpath "$2")}"
WORK="$(mktemp -d)"
export JRUN_HOME="$WORK/h"
APP="$WORK/p"
cp -r "$(dirname "$0")/../fixtures/gradle-spring" "$APP"
cd "$APP"
FILE=app/src/main/java/demo/app/HelloController.java
URL='http://127.0.0.1:18080/hello?name=x'
PID=
cleanup() { [[ -n "$PID" ]] && kill "$PID" 2>/dev/null; "$JRUN" stop 2>/dev/null; rm -rf "$WORK"; }
trap cleanup EXIT

now() { echo $(($(date +%s%N) / 1000000)); }
row() { printf '%-52s %6s ms\n' "$1" "$2"; }
median() { sort -n | awk '{v[NR]=$1} END {print v[int((NR+1)/2)]}'; }
edit() { sed -i.bak -E "s/return \"hola[0-9]* /return \"hola$1 /" "$FILE"; rm -f "$FILE.bak"; }
timed() { local s; s=$(now); "$@" >/dev/null 2>&1; echo $(($(now) - s)); }
edited() { edit "$1"; shift; timed "$@"; }
repeat() { local i; for i in 1 2 3 4 5 6 7; do timed "$@"; done | median; }
edits() { local i; for i in 1 2 3 4 5 6 7; do edited "$RANDOM" "$@"; done | median; }
wait_for() { until curl -s "$URL" 2>/dev/null | grep -q "$1"; do sleep 0.01; done; }
startup() { local s; s=$(now); "$@" >/dev/null 2>&1 & PID=$!; wait_for hola; row "$LABEL" $(($(now) - s)); }
shutdown() { kill -INT "$PID"; wait "$PID" 2>/dev/null || true; PID=; while curl -s "$URL" >/dev/null 2>&1; do sleep 0.05; done; }

row "jrun: primera vez (daemon, import y compilación)" "$(timed "$JRUN" build)"
for i in 1 2 3 4 5 6 7 8; do edited "$RANDOM" "$JRUN" build >/dev/null; done
row "jrun: sin cambios, hasta lanzar la JVM" "$(repeat "$JRUN" run --dry-run)"
row "jrun: un archivo editado, hasta lanzar la JVM" "$(edits "$JRUN" run --dry-run)"
LABEL="jrun: arranque hasta responder HTTP, sin CDS" startup "$JRUN" run
shutdown
until compgen -G "$JRUN_HOME/cds/*.jsa" >/dev/null; do sleep 0.1; done
LABEL="jrun: arranque hasta responder HTTP, con CDS" startup "$JRUN" run
shutdown
LABEL="jrun dev: arranque hasta responder HTTP, con CDS" startup "$JRUN" dev
for i in 1 2 3 4 5 6 7; do
  n=$RANDOM; s=$(now); edit "$n"; wait_for "hola$n "; echo $(($(now) - s))
done | median > "$WORK/swap"
row "jrun dev: guardar hasta ver el cambio por HTTP" "$(cat "$WORK/swap")"
shutdown

# El jrun anterior solo admite un módulo sin Lombok, así que se compara con un proyecto a su medida.
if [[ -n "$OLD" ]]; then
  mkdir -p "$WORK/s/src/main/java/demo"
  cd "$WORK/s"
  touch settings.gradle
  echo "plugins { id 'application' }" > build.gradle
  FILE=src/main/java/demo/M.java
  echo 'package demo; public class M { static String s() { return "hola "; } public static void main(String[] a) { System.out.println(s()); } }' > "$FILE"
  for bin in "$OLD" "$JRUN"; do
    name="proyecto pequeño, jrun nuevo"
    [[ "$bin" == "$OLD" ]] && name="proyecto pequeño, jrun anterior"
    timed "$bin" run > /dev/null
    for i in 1 2 3; do edited "$RANDOM" "$bin" run > /dev/null; done
    row "$name: editar y ejecutar" "$(edits "$bin" run)"
  done
  cd "$APP"
fi
gradle -q classes >/dev/null 2>&1
LABEL="gradle bootRun (daemon caliente): arranque hasta HTTP" startup gradle -q :app:bootRun
