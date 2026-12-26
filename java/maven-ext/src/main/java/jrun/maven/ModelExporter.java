package jrun.maven;

import java.io.File;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import javax.inject.Inject;
import javax.inject.Named;
import javax.inject.Singleton;
import org.apache.maven.AbstractMavenLifecycleParticipant;
import org.apache.maven.MavenExecutionException;
import org.apache.maven.RepositoryUtils;
import org.apache.maven.execution.MavenSession;
import org.apache.maven.model.Plugin;
import org.apache.maven.model.PluginExecution;
import org.apache.maven.model.Resource;
import org.apache.maven.project.DefaultDependencyResolutionRequest;
import org.apache.maven.project.MavenProject;
import org.apache.maven.project.ProjectDependenciesResolver;
import org.codehaus.plexus.util.xml.Xpp3Dom;
import org.eclipse.aether.RepositorySystem;
import org.eclipse.aether.artifact.DefaultArtifact;
import org.eclipse.aether.collection.CollectRequest;
import org.eclipse.aether.graph.Dependency;
import org.eclipse.aether.resolution.ArtifactResult;
import org.eclipse.aether.resolution.DependencyRequest;

/** Al terminar el build escribe un JSON por módulo con lo que jrun necesita para compilar y ejecutar. */
@Named("jrun")
@Singleton
public final class ModelExporter extends AbstractMavenLifecycleParticipant {
    private final ProjectDependenciesResolver resolver;
    private final RepositorySystem repositories;
    private final Map<String, String> outputs = new HashMap<>();

    @Inject
    public ModelExporter(ProjectDependenciesResolver resolver, RepositorySystem repositories) {
        this.resolver = resolver;
        this.repositories = repositories;
    }

    /** target/classes es de jrun: durante el import, Maven deja sus recursos en otra carpeta. */
    @Override
    public void afterProjectsRead(MavenSession session) {
        String tool = session.getUserProperties().getProperty("jrun.tool");
        if (tool == null) {
            return;
        }
        for (MavenProject p : session.getProjects()) {
            outputs.put(id(p), p.getBuild().getOutputDirectory());
            p.getBuild().setOutputDirectory(Paths.get(tool, fileName(p)).toString());
        }
    }

    @Override
    public void afterSessionEnd(MavenSession session) throws MavenExecutionException {
        String out = session.getUserProperties().getProperty("jrun.out");
        if (out == null || session.getResult().hasExceptions()) {
            return;
        }
        Map<String, MavenProject> reactor = new HashMap<>();
        for (MavenProject p : session.getProjects()) {
            reactor.put(p.getGroupId() + ":" + p.getArtifactId(), p);
        }
        try {
            for (MavenProject p : session.getProjects()) {
                if (!"pom".equals(p.getPackaging())) {
                    Path file = Paths.get(out, fileName(p) + ".json");
                    Files.write(file, json(export(session, p, reactor)).getBytes(StandardCharsets.UTF_8));
                }
            }
        } catch (Exception e) {
            throw new MavenExecutionException("jrun: no se pudo exportar el modelo: " + e.getMessage(), e);
        }
    }

    private static String id(MavenProject p) {
        return p.getGroupId() + ":" + p.getArtifactId();
    }

    private static String fileName(MavenProject p) {
        return id(p).replaceAll("[^A-Za-z0-9._-]+", "_");
    }

    private Map<String, Object> export(MavenSession session, MavenProject p, Map<String, MavenProject> reactor)
            throws Exception {
        Map<String, Object> m = new LinkedHashMap<>();
        m.put("id", id(p));
        m.put("dir", p.getBasedir().getAbsolutePath());
        List<String> sources = new ArrayList<>();
        for (String s : p.getCompileSourceRoots()) {
            // Salida de los procesadores de anotaciones: jrun genera la suya.
            if (!s.replace('\\', '/').endsWith("generated-sources/annotations")) {
                sources.add(s);
            }
        }
        m.put("sourceDirs", sources);
        List<String> resources = new ArrayList<>();
        for (Resource r : p.getBuild().getResources()) {
            if (r.getTargetPath() == null) {
                resources.add(r.getDirectory());
            }
        }
        m.put("resourceDirs", new ArrayList<>(new LinkedHashSet<>(resources)));
        m.put("output", outputs.get(id(p)));
        m.put("toolResources", p.getBuild().getOutputDirectory());

        boolean boot = p.getPlugin("org.springframework.boot:spring-boot-maven-plugin") != null
                || p.getArtifactId() != null && usesSpringBoot(p);
        List<Object> compile = new ArrayList<>();
        List<Object> runtime = new ArrayList<>();
        for (Dependency d : resolver.resolve(new DefaultDependencyResolutionRequest(p, session.getRepositorySession()))
                .getResolvedDependencies()) {
            String scope = d.getScope();
            if ("test".equals(scope)) {
                continue;
            }
            org.eclipse.aether.artifact.Artifact a = d.getArtifact();
            Map<String, Object> dep = new LinkedHashMap<>();
            String ga = a.getGroupId() + ":" + a.getArtifactId();
            if (reactor.containsKey(ga) && a.getClassifier().isEmpty()) {
                dep.put("module", ga);
            } else if ("pom".equals(a.getExtension())) {
                continue;
            } else {
                dep.put("path", a.getFile().getAbsolutePath());
            }
            if (!"runtime".equals(scope)) {
                compile.add(dep);
            }
            // spring-boot:run también incluye provided (por ejemplo, Tomcat en proyectos war).
            if (boot || "compile".equals(scope) || "runtime".equals(scope)) {
                runtime.add(dep);
            }
        }
        m.put("compile", compile);
        m.put("runtime", runtime);
        compiler(session, p, m);

        String main = null;
        Plugin plugin = p.getPlugin("org.springframework.boot:spring-boot-maven-plugin");
        if (plugin != null && plugin.getConfiguration() instanceof Xpp3Dom) {
            main = text((Xpp3Dom) plugin.getConfiguration(), "mainClass");
        }
        for (String k : Arrays.asList("start-class", "spring-boot.run.main-class", "exec.mainClass")) {
            main = main != null ? main : p.getProperties().getProperty(k);
        }
        m.put("mainClass", main == null || main.contains("${") ? null : main);
        for (String l : Arrays.asList("kotlin", "groovy", "scala")) {
            if (new File(p.getBasedir(), "src/main/" + l).isDirectory()) {
                m.put("unsupported", l);
            }
        }
        return m;
    }

    private static boolean usesSpringBoot(MavenProject p) {
        for (org.apache.maven.model.Dependency d : p.getDependencies()) {
            if ("org.springframework.boot".equals(d.getGroupId())) {
                return true;
            }
        }
        return false;
    }

    private void compiler(MavenSession session, MavenProject p, Map<String, Object> m) throws Exception {
        Xpp3Dom conf = null;
        Plugin plugin = p.getPlugin("org.apache.maven.plugins:maven-compiler-plugin");
        if (plugin != null) {
            conf = (Xpp3Dom) plugin.getConfiguration();
            for (PluginExecution e : plugin.getExecutions()) {
                if ("default-compile".equals(e.getId()) && e.getConfiguration() != null) {
                    conf = Xpp3Dom.mergeXpp3Dom(new Xpp3Dom((Xpp3Dom) e.getConfiguration()), conf);
                }
            }
        }
        String release = option(p, conf, "release", "maven.compiler.release");
        m.put("release", release == null ? null : Integer.valueOf(release.startsWith("1.") ? release.substring(2) : release));
        m.put("source", option(p, conf, "source", "maven.compiler.source"));
        m.put("target", option(p, conf, "target", "maven.compiler.target"));
        String encoding = option(p, conf, "encoding", "project.build.sourceEncoding");
        m.put("encoding", encoding);

        List<String> args = new ArrayList<>();
        if ("true".equals(option(p, conf, "parameters", "maven.compiler.parameters"))) {
            args.add("-parameters");
        }
        Xpp3Dom list = conf == null ? null : conf.getChild("compilerArgs");
        if (list != null) {
            for (Xpp3Dom a : list.getChildren()) {
                args.add(a.getValue());
            }
        }
        String single = option(p, conf, "compilerArgument", "");
        if (single != null) {
            args.add(single);
        }
        m.put("args", args);

        String proc = option(p, conf, "proc", "maven.compiler.proc");
        Xpp3Dom paths = conf == null ? null : conf.getChild("annotationProcessorPaths");
        List<String> files = new ArrayList<>();
        if (!"none".equals(proc) && paths != null && paths.getChildCount() > 0) {
            CollectRequest request = new CollectRequest();
            request.setRepositories(p.getRemoteProjectRepositories());
            for (Xpp3Dom path : paths.getChildren()) {
                String group = text(path, "groupId");
                String artifact = text(path, "artifactId");
                String version = text(path, "version");
                version = version != null ? version : managedVersion(p, group, artifact);
                String type = text(path, "type");
                request.addDependency(new Dependency(new DefaultArtifact(group, artifact,
                        text(path, "classifier"), type == null ? "jar" : type, version), "runtime"));
            }
            for (ArtifactResult r : repositories.resolveDependencies(session.getRepositorySession(),
                    new DependencyRequest(request, null)).getArtifactResults()) {
                files.add(r.getArtifact().getFile().getAbsolutePath());
            }
        }
        m.put("processorPath", files);
        m.put("discoverProcessors", files.isEmpty() && !"none".equals(proc));
    }

    private static String managedVersion(MavenProject p, String group, String artifact) throws IOException {
        List<org.apache.maven.model.Dependency> all = new ArrayList<>(p.getDependencies());
        if (p.getDependencyManagement() != null) {
            all.addAll(p.getDependencyManagement().getDependencies());
        }
        for (org.apache.maven.model.Dependency d : all) {
            if (d.getGroupId().equals(group) && d.getArtifactId().equals(artifact)) {
                return d.getVersion();
            }
        }
        throw new IOException("falta la versión del procesador " + group + ":" + artifact);
    }

    private static String option(MavenProject p, Xpp3Dom conf, String name, String property) {
        String v = conf == null ? null : text(conf, name);
        v = v != null ? v : p.getProperties().getProperty(property);
        return v == null || v.trim().isEmpty() ? null : v.trim();
    }

    private static String text(Xpp3Dom node, String child) {
        Xpp3Dom c = node.getChild(child);
        return c == null || c.getValue() == null || c.getValue().trim().isEmpty() ? null : c.getValue().trim();
    }

    /** JSON mínimo: evita añadir una biblioteca al classpath de Maven. */
    private static String json(Object v) {
        if (v == null || v instanceof Number || v instanceof Boolean) {
            return String.valueOf(v);
        }
        StringBuilder b = new StringBuilder();
        if (v instanceof Map) {
            b.append('{');
            for (Map.Entry<?, ?> e : ((Map<?, ?>) v).entrySet()) {
                b.append(b.length() > 1 ? "," : "").append(json(e.getKey())).append(':').append(json(e.getValue()));
            }
            return b.append('}').toString();
        }
        if (v instanceof List) {
            b.append('[');
            for (Object o : (List<?>) v) {
                b.append(b.length() > 1 ? "," : "").append(json(o));
            }
            return b.append(']').toString();
        }
        b.append('"');
        for (char c : v.toString().toCharArray()) {
            if (c == '"' || c == '\\') {
                b.append('\\').append(c);
            } else if (c < 0x20) {
                b.append(String.format("\\u%04x", (int) c));
            } else {
                b.append(c);
            }
        }
        return b.append('"').toString();
    }
}
