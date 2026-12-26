package jrun.daemon;

import java.util.List;
import java.util.Map;
import java.util.Set;

/** Lo que jrun recuerda de cada clase compilada. Inmutable una vez creada. */
final class ClassInfo {
    /** Lo visible desde otras clases: decide a quién hay que recompilar. */
    static final class Sig {
        String api;
        /** Constantes que javac copia en quien las usa, sin dejar rastro en su bytecode. */
        Map<String, String> constants;
        /** Clase de primer nivel (no anidada, local ni anónima). */
        boolean topLevel;
    }

    /** Nombre interno: a/b/C$D. */
    String name;
    /** Archivos fuente de los que procede. */
    Set<String> sources;
    Sig sig;
    /** Tipos mencionados en el bytecode, sin los del JDK. */
    Set<String> refs;
    List<String> supers;

    String bytes;
    /** Miembros y atributos que HotSpot no permite cambiar en caliente. */
    List<String> shape;
    String annotations;
    boolean annotated;
    /** Código que solo se ejecuta al arrancar o al crear el objeto. */
    String startup;

    /** 0: sin main; 1: public static void main(String[]); 2: main de instancia (Java 25+). */
    int main;
    boolean springBoot;
}
