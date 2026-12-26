package jrun.daemon;

import java.util.ArrayList;
import java.util.Collection;
import java.util.Collections;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import java.util.TreeMap;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.Opcodes;
import org.objectweb.asm.commons.ClassRemapper;
import org.objectweb.asm.commons.Remapper;
import org.objectweb.asm.tree.AnnotationNode;
import org.objectweb.asm.tree.ClassNode;
import org.objectweb.asm.tree.FieldNode;
import org.objectweb.asm.tree.InnerClassNode;
import org.objectweb.asm.tree.MethodNode;
import org.objectweb.asm.tree.ParameterNode;
import org.objectweb.asm.tree.RecordComponentNode;

final class ClassAnalyzer {
    private static final Set<String> CONFIGURATION = Set.of(
            "Lorg/springframework/context/annotation/Configuration;",
            "Lorg/springframework/boot/autoconfigure/SpringBootApplication;",
            "Lorg/springframework/boot/SpringBootConfiguration;",
            "Lorg/springframework/boot/autoconfigure/AutoConfiguration;");
    private static final Set<String> STARTUP_METHODS = Set.of(
            "Lorg/springframework/context/annotation/Bean;",
            "Ljakarta/annotation/PostConstruct;",
            "Ljavax/annotation/PostConstruct;");
    private static final int JAVA_25 = 69;

    private ClassAnalyzer() {
    }

    static ClassInfo analyze(byte[] bytes, Set<String> sources) {
        ClassReader reader = new ClassReader(bytes);
        ClassInfo info = new ClassInfo();
        info.sources = sources;
        info.bytes = Hash.of(bytes);
        info.refs = refs(reader);

        ClassNode c = new ClassNode();
        reader.accept(c, ClassReader.SKIP_FRAMES | ClassReader.SKIP_DEBUG);
        info.name = c.name;
        info.refs.remove(c.name);
        info.supers = new ArrayList<>(c.interfaces);
        if (c.superName != null) {
            info.supers.add(c.superName);
        }
        info.sig = sig(c);
        info.shape = shape(c);

        StringBuilder annotations = new StringBuilder();
        annotations.append(text(c.visibleAnnotations));
        boolean config = has(c.visibleAnnotations, CONFIGURATION);
        for (FieldNode f : c.fields) {
            member(annotations, f.name, text(f.visibleAnnotations));
        }
        for (MethodNode m : c.methods) {
            String own = text(m.visibleAnnotations);
            String params = params(m.visibleParameterAnnotations);
            member(annotations, m.name + m.desc, own + (params.contains("@") ? params : ""));
            config |= has(m.visibleAnnotations, Set.of("Lorg/springframework/context/annotation/Bean;"));
        }
        info.annotations = Hash.of(annotations.toString());
        info.annotated = c.visibleAnnotations != null && !c.visibleAnnotations.isEmpty();
        info.springBoot = has(c.visibleAnnotations,
                Set.of("Lorg/springframework/boot/autoconfigure/SpringBootApplication;"));

        StringBuilder startup = new StringBuilder();
        for (MethodNode m : c.methods) {
            if (config || isStartup(m)) {
                startup.append(m.name).append(m.desc).append(body(c, m)).append('\n');
            }
            info.main = info.main == 1 ? 1 : Math.max(info.main, mainKind(c, m));
            if (isStaticMain(m)) {
                info.main = 1;
            }
        }
        info.startup = Hash.of(startup.toString());
        return info;
    }

    /** Solo cuentan los miembros anotados: añadir uno sin anotaciones es un cambio de estructura. */
    private static void member(StringBuilder b, String name, String annotations) {
        if (!annotations.isEmpty()) {
            b.append(name).append(annotations).append('\n');
        }
    }

    private static Set<String> refs(ClassReader reader) {
        Set<String> refs = new HashSet<>();
        reader.accept(new ClassRemapper(new ClassNode(), new Remapper() {
            @Override
            public String map(String name) {
                if (!name.startsWith("java/") && !name.startsWith("javax/") && !name.startsWith("jdk/")) {
                    refs.add(name.intern());
                }
                return name;
            }
        }), ClassReader.SKIP_FRAMES);
        return refs;
    }

    private static ClassInfo.Sig sig(ClassNode c) {
        ClassInfo.Sig sig = new ClassInfo.Sig();
        sig.constants = new TreeMap<>();
        List<String> api = new ArrayList<>();
        api.add("class " + (c.access & ~Opcodes.ACC_SUPER) + c.signature + c.superName + c.interfaces
                + c.permittedSubclasses + text(c.visibleAnnotations) + text(c.invisibleAnnotations));
        boolean topLevel = c.outerClass == null;
        for (InnerClassNode i : c.innerClasses) {
            if (i.name.equals(c.name)) {
                topLevel = false;
                api.add("self " + i.access);
            } else if (c.name.equals(i.outerName) && (i.access & Opcodes.ACC_PRIVATE) == 0) {
                api.add("inner " + i.name + i.access);
            }
        }
        sig.topLevel = topLevel;
        for (FieldNode f : c.fields) {
            if (hidden(f.access)) {
                continue;
            }
            api.add("field " + f.access + f.name + f.desc + f.signature
                    + text(f.visibleAnnotations) + text(f.invisibleAnnotations));
            if (f.value != null) {
                sig.constants.put(f.name, f.value.getClass().getSimpleName() + ":" + f.value);
            }
        }
        for (MethodNode m : c.methods) {
            if (hidden(m.access)) {
                continue;
            }
            StringBuilder names = new StringBuilder();
            if (m.parameters != null) {
                for (ParameterNode p : m.parameters) {
                    names.append(p.name).append(',');
                }
            }
            api.add("method " + m.access + m.name + m.desc + m.signature + m.exceptions + names
                    + value(m.annotationDefault) + text(m.visibleAnnotations) + text(m.invisibleAnnotations)
                    + params(m.visibleParameterAnnotations) + params(m.invisibleParameterAnnotations));
        }
        if (c.recordComponents != null) {
            for (RecordComponentNode r : c.recordComponents) {
                api.add("record " + r.name + r.descriptor + r.signature + text(r.visibleAnnotations));
            }
        }
        Collections.sort(api);
        sig.api = Hash.of(String.join("\n", api));
        return sig;
    }

    private static List<String> shape(ClassNode c) {
        List<String> shape = new ArrayList<>();
        shape.add("herencia " + c.superName + " " + c.interfaces + " " + c.access + " " + c.permittedSubclasses);
        shape.add("clases internas " + c.nestHostClass + " " + sorted(c.nestMembers));
        List<String> fields = new ArrayList<>();
        for (FieldNode f : c.fields) {
            fields.add("campo " + f.name + " " + f.desc + " " + f.access);
        }
        shape.addAll(fields);
        List<String> methods = new ArrayList<>();
        for (MethodNode m : c.methods) {
            methods.add("método " + m.name + m.desc + " " + m.access);
        }
        Collections.sort(methods);
        shape.addAll(methods);
        if (c.recordComponents != null) {
            for (RecordComponentNode r : c.recordComponents) {
                shape.add("componente " + r.name + " " + r.descriptor);
            }
        }
        return shape;
    }

    private static boolean isStartup(MethodNode m) {
        return m.name.startsWith("<") || isStaticMain(m) || has(m.visibleAnnotations, STARTUP_METHODS)
                || (m.name.equals("run") && (m.desc.equals("([Ljava/lang/String;)V")
                || m.desc.equals("(Lorg/springframework/boot/ApplicationArguments;)V")));
    }

    private static boolean isStaticMain(MethodNode m) {
        return m.name.equals("main") && m.desc.equals("([Ljava/lang/String;)V")
                && (m.access & Opcodes.ACC_STATIC) != 0 && (m.access & Opcodes.ACC_PUBLIC) != 0;
    }

    private static int mainKind(ClassNode c, MethodNode m) {
        boolean candidate = (c.version & 0xffff) >= JAVA_25 && m.name.equals("main")
                && (m.access & Opcodes.ACC_PRIVATE) == 0
                && (m.desc.equals("([Ljava/lang/String;)V") || m.desc.equals("()V"));
        return candidate ? 2 : 0;
    }

    /** Hash del código sin números de línea: mover un método de sitio no cuenta como cambio. */
    private static String body(ClassNode c, MethodNode m) {
        ClassWriter w = new ClassWriter(0);
        w.visit(c.version, Opcodes.ACC_PUBLIC, "X", null, "java/lang/Object", null);
        m.accept(w);
        return Hash.of(w.toByteArray());
    }

    private static boolean hidden(int access) {
        return (access & (Opcodes.ACC_PRIVATE | Opcodes.ACC_SYNTHETIC)) != 0;
    }

    private static boolean has(List<AnnotationNode> list, Set<String> wanted) {
        return list != null && list.stream().anyMatch(a -> wanted.contains(a.desc));
    }

    private static Collection<String> sorted(List<String> l) {
        return l == null ? List.of() : l.stream().sorted().toList();
    }

    private static String params(List<AnnotationNode>[] params) {
        if (params == null) {
            return "";
        }
        StringBuilder b = new StringBuilder();
        for (List<AnnotationNode> p : params) {
            b.append('(').append(text(p)).append(')');
        }
        return b.toString();
    }

    private static String text(List<AnnotationNode> list) {
        if (list == null) {
            return "";
        }
        return list.stream().map(ClassAnalyzer::value).sorted().toList().toString();
    }

    private static String value(Object v) {
        if (v == null) {
            return "";
        }
        if (v instanceof AnnotationNode a) {
            StringBuilder b = new StringBuilder("@").append(a.desc);
            if (a.values != null) {
                a.values.forEach(x -> b.append(value(x)).append(';'));
            }
            return b.toString();
        }
        if (v instanceof List<?> l) {
            return l.stream().map(ClassAnalyzer::value).toList().toString();
        }
        if (v instanceof String[] e) {
            return String.join(".", e);
        }
        if (v.getClass().isArray()) {
            StringBuilder b = new StringBuilder("[");
            for (int i = 0; i < java.lang.reflect.Array.getLength(v); i++) {
                b.append(java.lang.reflect.Array.get(v, i)).append(',');
            }
            return b.append(']').toString();
        }
        return v.toString();
    }
}
