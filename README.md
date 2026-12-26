# jrun

Compila y ejecuta proyectos Java desde la terminal con la rapidez de un IDE.

```bash
jrun run            # compila lo que cambió y ejecuta la app
jrun dev            # además, aplica los cambios al guardar
```

Funciona con Spring Boot, proyectos Gradle y Maven de uno o varios módulos, Lombok, MapStruct, carpetas sin
herramienta de build y archivos `.java` sueltos. Sistemas: Linux, WSL y macOS.

## Por qué es rápido

Un IDE es rápido porque no empieza de cero cada vez. jrun hace lo mismo con un daemon en segundo plano:

- **javac caliente.** El compilador y los procesadores de anotaciones viven en el daemon.
- **Compilación incremental.** Si cambia el cuerpo de un método se compila un archivo; si cambia una firma, también
  quienes la usan.
- **Gradle y Maven solo para leer el proyecto.** Vuelven a ejecutarse únicamente si cambia un archivo de build.
- **Hot swap.** `jrun dev` cambia el código de la app sin reiniciarla cuando la JVM lo permite.
- **AppCDS.** Tras la primera ejecución guarda las clases de las dependencias ya procesadas.

Medido con `scripts/bench.sh` en un portátil con WSL2 y JDK 21, sobre `fixtures/gradle-spring`:

| | |
|---|---|
| Sin cambios, hasta lanzar la JVM | 10 ms |
| Un archivo editado, hasta lanzar la JVM | 30 ms |
| `jrun dev`: guardar hasta ver el cambio por HTTP | 89 ms |
| Arranque de Spring Boot hasta responder, sin / con CDS | 996 / 559 ms |
| Lo mismo con `gradle bootRun` | 1444 ms |

## Qué guarda y dónde

| | |
|---|---|
| `target/classes` de cada módulo | Clases y recursos, igual que Maven y los IDE. También en proyectos Gradle y simples |
| `target/generated-sources/annotations` | Código generado por MapStruct y otros procesadores |
| `.jrun/` en la raíz | Lo que jrun recuerda: módulos, dependencias entre clases y huellas de cada archivo |
| Memoria del daemon | Lo mismo que `.jrun/`, más javac y las bibliotecas ya abiertas |
| `~/.jrun/` | Daemon, archivos CDS y salida de los `.java` sueltos |

Puedes alternar jrun con Maven o tu IDE sobre el mismo `target`: jrun detecta los archivos que ellos cambiaron o borraron
y recompila solo esos. También borra de `target/classes` las clases que no salen del código actual. Si crea `target` o
`.jrun`, los oculta a git.

## Instalación

Hace falta un JDK 17 o superior; si no tienes, `jrun jdk install`. El proyecto puede usar otro, desde Java 8.

Descarga el paquete de tu sistema de la página de *releases* y deja `jrun` en tu `PATH`. Para compilarlo
necesitas Go, Gradle y un JDK 21 o superior:

```bash
scripts/build.sh    # crea dist/jrun
```

## Comandos

| Comando | Qué hace |
|---|---|
| `jrun run [Archivo.java] [-- args]` | Compila lo que cambió y ejecuta la app |
| `jrun dev [Archivo.java] [-- args]` | Igual, y aplica los cambios al guardar |
| `jrun reload` | Pide al `jrun dev` del proyecto que aplique los cambios, desde otra terminal o un script |
| `jrun build` | Compila sin ejecutar |
| `jrun status` / `jrun stop` | Muestra o detiene los daemons (se cierran solos tras una hora sin uso) |
| `jrun doctor` | Revisa el JDK, el proyecto y el entorno |
| `jrun jdk install [versión]` | Instala Eclipse Temurin en `~/.jdks`; sin versión, la última LTS |
| `jrun jdk list` | Muestra los JDK instalados |
| `jrun clean` | Borra `.jrun` y lo que jrun dejó en `target`; no toca JAR ni otros archivos |

| Opción | |
|---|---|
| `-C <carpeta>` | Carpeta del proyecto |
| `--module <módulo>` | Módulo, si hay varios ejecutables (`app`, `:app` o su carpeta) |
| `--main <clase>` | Clase principal, si hay varias |
| `--jvm-arg <arg>` | Argumento para la JVM; se puede repetir |
| `--debug[=puerto]` | Abre el puerto de depuración (5005) |
| `--refresh` | Vuelve a importar el proyecto y recompila todo |
| `--dry-run` | Solo en `run`: muestra el comando `java` |
| `--no-watch` | Solo en `dev`: recarga solo con `jrun reload` |
| `-v` | Muestra la salida de Gradle/Maven, los avisos de javac y el comando `java` |

Los mensajes de jrun van a stderr; stdout queda para la app. El código de salida es el de la app.

## Qué pasa al guardar en `jrun dev`

| Cambio | Resultado |
|---|---|
| Cuerpo de un método | Hot swap |
| `static/`, `public/`, `templates/` | Se copia, sin tocar la app |
| Campos, métodos, lambdas o herencia | Reinicio (hot swap con [JetBrains Runtime](https://github.com/JetBrains/JetBrainsRuntime)) |
| Anotaciones, constructores, valores iniciales, `main`, `@Bean` | Reinicio: la JVM lo aceptaría, pero no tendría efecto |
| `application.yml` y demás recursos | Reinicio |
| No compila | La app sigue con la versión anterior |

jrun siempre indica qué hizo y, si reinicia, por qué.

## Qué JDK usa

Por orden: `.sdkmanrc`, `JAVA_HOME`, la versión activa de SDKMAN!, `PATH` y las instaladas en `~/.sdkman`, `~/.jdks`,
`~/.gradle/jdks`, `/usr/lib/jvm` o `/Library/Java/JavaVirtualMachines`. Si el proyecto declara un toolchain de Gradle, manda el
toolchain.

## Proyectos grandes

`jrun build -v` muestra en qué se va el tiempo de cada módulo. El daemon usa como máximo 2 GB, que devuelve al sistema tras
un minuto sin uso; para darle más, `JRUN_DAEMON_OPTS=-Xmx6g`. Los módulos independientes se compilan a la vez.

## Límites

- Solo compila Java. Si un módulo tiene Kotlin, Groovy o Scala, lo dice y se detiene.
- No ejecuta tests.
- Todo va por classpath: `module-info.java` se ignora.
- Con JDK 17 como daemon, un módulo con MapStruct u otro generador de código se recompila entero en cada cambio. Con
  JDK 18 o superior es incremental.
- Con un archivo CDS, los JAR van antes que las clases del proyecto en el classpath. Si algún nombre coincide, jrun no
  usa CDS. No compara lo que hay en `META-INF`.
- En WSL, deja los proyectos en el disco de Linux. En `/mnt/c` todo es más lento y los avisos de cambios pueden no llegar.

## Desarrollo

```
cmd/, internal/   cliente en Go: detecta el proyecto, lanza la app, vigila archivos
java/daemon       modelo, compilación incremental, hot swap, CDS
java/agent        agente que redefine clases dentro de la app
java/maven-ext    extensión que exporta el modelo de Maven
fixtures/         proyectos de prueba
```

```bash
(cd java && gradle assets test)      # JAR y pruebas del compilador, con un fuzzer que compara con compilaciones limpias
go test ./...
go test -tags e2e ./test/e2e         # binario real contra fixtures/
scripts/bench.sh dist/jrun
```

`JRUN_TEST_JDK8` y `JRUN_TEST_JBR` activan las pruebas con Java 8 y JetBrains Runtime.
