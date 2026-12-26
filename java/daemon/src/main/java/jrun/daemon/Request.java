package jrun.daemon;

import java.util.List;
import java.util.Map;

/** Mensaje del cliente. Una línea JSON; los campos que no aplican a la orden quedan vacíos. */
final class Request {
    String cmd;
    /** Raíz del proyecto (la del build completo, no la del módulo). */
    String root;
    /** Carpeta desde la que se pidió: elige el módulo por defecto. */
    String dir;
    /** Donde guardar modelo, clases y estado. */
    String state;
    /** gradle, maven o simple. */
    String build;
    /** Archivo .java indicado por el usuario. */
    String file;
    String module;
    String main;
    boolean refresh;
    String javaHome;
    Map<String, String> env = Map.of();

    boolean dev;
    int debugPort;
    List<String> jvmArgs = List.of();
    List<String> appArgs = List.of();

    String session;
    String id;
    boolean ok;
    String text;
}
