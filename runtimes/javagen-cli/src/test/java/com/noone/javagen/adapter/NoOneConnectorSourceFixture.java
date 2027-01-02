package com.noone.javagen.adapter;

import javax.tools.ToolProvider;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Comparator;

public final class NoOneConnectorSourceFixture {
    private static volatile byte[] currentConnector;

    private NoOneConnectorSourceFixture() {
    }

    public static byte[] compileCurrentConnector() throws Exception {
        byte[] current = currentConnector;
        if (current != null) return current;
        Path output = Files.createTempDirectory("noone-current-connector-");
        try {
            Path source = projectPath("runtimes/connectors/java/NoOneConnector.java");
            int result = ToolProvider.getSystemJavaCompiler().run(null, null, null,
                    "--release", "8", "-d", output.toString(), source.toString());
            if (result != 0) throw new AssertionError("当前 Java 连接器编译失败: " + result);
            current = Files.readAllBytes(output.resolve("NoOneConnector.class"));
            org.objectweb.asm.tree.ClassNode node = new org.objectweb.asm.tree.ClassNode(org.objectweb.asm.Opcodes.ASM9);
            new org.objectweb.asm.ClassReader(current).accept(node, org.objectweb.asm.ClassReader.SKIP_FRAMES);
            node.version = org.objectweb.asm.Opcodes.V1_5;
            org.objectweb.asm.ClassWriter writer = new org.objectweb.asm.ClassWriter(0);
            node.accept(writer);
            current = writer.toByteArray();
            currentConnector = current;
            return current;
        } finally {
            deleteTree(output);
        }
    }

    static byte[] projectBytes(String relative) throws IOException {
        return Files.readAllBytes(projectPath(relative));
    }

    static Path projectPath(String relative) throws IOException {
        Path direct = Path.of(relative).toAbsolutePath().normalize();
        if (Files.isRegularFile(direct)) return direct;
        Path parent = Path.of("..", relative).toAbsolutePath().normalize();
        if (Files.isRegularFile(parent)) return parent;
        Path repoRoot = Path.of("..", "..", relative).toAbsolutePath().normalize();
        if (Files.isRegularFile(repoRoot)) return repoRoot;
        throw new IOException("项目测试夹具不存在: " + relative);
    }

    private static void deleteTree(Path root) throws IOException {
        if (!Files.exists(root)) return;
        try (var paths = Files.walk(root)) {
            for (Path path : paths.sorted(Comparator.reverseOrder()).toList()) Files.delete(path);
        }
    }
}
