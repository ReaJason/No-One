import org.cyclonedx.gradle.CyclonedxDirectTask
import java.security.MessageDigest
import java.util.concurrent.TimeUnit
import java.util.zip.Deflater
import java.util.zip.ZipEntry
import java.util.zip.ZipFile
import java.util.zip.ZipOutputStream

buildscript {
    repositories {
        mavenCentral()
    }
    dependencies {
        classpath("org.ow2.asm:asm:9.10.1")
        classpath("org.ow2.asm:asm-tree:9.10.1")
        classpath("org.ow2.asm:asm-commons:9.10.1")
    }
}

plugins {
    java
    application
    id("org.cyclonedx.bom") version "3.1.0"
}

group = "com.noone"
version = "1.0.0"

java {
    toolchain {
        languageVersion.set(JavaLanguageVersion.of(17))
    }
}

repositories {
    mavenCentral()
    maven {
        url = uri("https://central.sonatype.com/repository/maven-snapshots/")
        mavenContent {
            snapshotsOnly()
        }
    }
    maven { url = uri("https://maven.aliyun.com/repository/central") }
}

dependencyLocking {
    lockAllConfigurations()
}

configurations.configureEach {
    resolutionStrategy.cacheChangingModulesFor(0, TimeUnit.SECONDS)
}

configurations.testRuntimeClasspath {
    exclude(group = "io.github.reajason", module = "memshell-party-stub-jetty")
    exclude(group = "io.github.reajason", module = "memshell-party-stub-tomcat")
}

configurations {
    create("nettyLatestTestImplementation") {
        extendsFrom(configurations.testImplementation.get())
    }
    create("nettyLatestTestRuntimeOnly") {
        extendsFrom(configurations.testRuntimeOnly.get())
    }
    create("nettyLatestTestRuntimeClasspath") {
        extendsFrom(
            configurations["nettyLatestTestImplementation"],
            configurations["nettyLatestTestRuntimeOnly"],
        )
    }
}

val memshellPartyVersion = "3.4.0-SNAPSHOT"

dependencies {
    implementation(platform("io.github.reajason:memshell-party-bom:$memshellPartyVersion"))
    implementation("io.github.reajason:memshell-party-core")
    // server-all is a BOM (packaging=pom), not a JAR aggregate. Import its
    // complete module set; each version is managed by the BOM, not pinned here.
    implementation(platform("io.github.reajason:memshell-party-server-all"))
    implementation("io.github.reajason:memshell-party-server-servlet")
    implementation("io.github.reajason:memshell-party-server-spring-webmvc")
    implementation("io.github.reajason:memshell-party-server-spring-webflux")
    implementation("io.github.reajason:memshell-party-server-xxljob")
    implementation("io.github.reajason:memshell-party-shelltool-suo5")
    implementation("io.github.reajason:memshell-party-packer")
    implementation("com.google.code.gson:gson:2.11.0")
    implementation("org.benf:cfr:0.152")
    runtimeOnly("org.eclipse.jdt:ecj:3.44.0")

    compileOnly("javax.servlet:javax.servlet-api:3.1.0")
    compileOnly("javax.websocket:javax.websocket-api:1.1")
    compileOnly("org.apache.tomcat:tomcat-catalina:9.0.98")
    compileOnly("org.eclipse.jetty:jetty-server:9.4.54.v20240208")
    compileOnly("org.springframework:spring-webmvc:5.3.39")
    compileOnly("org.springframework:spring-webflux:5.3.39")
    compileOnly("io.projectreactor:reactor-core:3.5.20")
    compileOnly("io.projectreactor.netty:reactor-netty-core:1.1.25")
    compileOnly("io.netty:netty-codec-http:4.1.115.Final")

    testImplementation("org.junit.jupiter:junit-jupiter:5.11.4")
    testRuntimeOnly("org.junit.platform:junit-platform-launcher")
    testImplementation("javax.servlet:javax.servlet-api:3.1.0")
    testImplementation("jakarta.servlet:jakarta.servlet-api:6.0.0")
    testImplementation("org.apache.tomcat:tomcat-catalina:9.0.98")
    testImplementation("org.springframework:spring-webmvc:5.3.39")
    testImplementation("org.springframework:spring-webflux:5.3.39")
    testImplementation("io.projectreactor:reactor-core:3.5.20")
    testImplementation("io.projectreactor.netty:reactor-netty-http:1.0.39")
    testImplementation("org.springframework.boot:spring-boot:2.7.18")
    "nettyLatestTestImplementation"("io.projectreactor.netty:reactor-netty-http:1.1.25")
    testImplementation("org.apache.tomcat.embed:tomcat-embed-core:9.0.98")
    testImplementation("org.apache.tomcat.embed:tomcat-embed-websocket:9.0.98")
    testImplementation("org.eclipse.jetty:jetty-server:9.4.54.v20240208")
    testImplementation("org.eclipse.jetty:jetty-servlet:9.4.54.v20240208")
    testImplementation("io.undertow:undertow-servlet:2.2.20.Final")
    testImplementation("org.quartz-scheduler:quartz:2.3.2")
    testImplementation("com.xuxueli:xxl-job-core:2.4.1")
    testImplementation("io.grpc:grpc-api:1.68.1")
    testImplementation("io.grpc:grpc-core:1.68.1")
    testImplementation("io.grpc:grpc-inprocess:1.68.1")
    testImplementation("org.apache.dubbo:dubbo:3.3.1")
    testImplementation("org.springframework.cloud:spring-cloud-gateway-server:3.1.9")
}

application {
    mainClass.set("com.noone.javagen.Main")
}

tasks.withType<JavaCompile>().configureEach {
    options.encoding = "UTF-8"
}

tasks.named<JavaCompile>("compileJava") {
    options.release.set(8)
    outputs.cacheIf { false }
    doLast {
        val baseClass = destinationDirectory.get().file(
            "com/noone/javagen/adapter/NoOneAdapterBase.class"
        ).asFile
        val node = org.objectweb.asm.tree.ClassNode(org.objectweb.asm.Opcodes.ASM9)
        org.objectweb.asm.ClassReader(baseClass.readBytes()).accept(node, 0)
        node.version = org.objectweb.asm.Opcodes.V1_6
        val writer = org.objectweb.asm.ClassWriter(0)
        node.accept(writer)
        baseClass.writeBytes(writer.toByteArray())

        val bridgeFiles = destinationDirectory.get().dir("com/noone/javagen/bridge").asFile
            .listFiles { file -> file.isFile && file.extension == "class" }
            ?.sortedBy { it.name }
            ?: emptyList()
        val expectedBridges = setOf(
            "NoOneServletStreamBridge.class",
            "NoOneServletStreamBridge_j8.class",
            "NoOneWebFluxStreamBridge.class",
            "NoOneNettyStreamBridge.class",
        )
        if (bridgeFiles.map { it.name }.toSet() != expectedBridges) {
            throw GradleException("Stream bridges must compile to exactly four independent classes: $bridgeFiles")
        }
        for (bridge in bridgeFiles) {
            val bridgeNode = org.objectweb.asm.tree.ClassNode(org.objectweb.asm.Opcodes.ASM9)
            org.objectweb.asm.ClassReader(bridge.readBytes()).accept(bridgeNode, 0)
            if (bridgeNode.innerClasses.isNotEmpty()) {
                bridgeNode.innerClasses.clear()
                bridgeNode.nestMembers = null
                bridgeNode.nestHostClass = null
            }
            bridgeNode.version = when (bridge.name) {
                "NoOneServletStreamBridge.class" -> org.objectweb.asm.Opcodes.V1_6
                else -> org.objectweb.asm.Opcodes.V1_8
            }
            val bridgeWriter = org.objectweb.asm.ClassWriter(0)
            bridgeNode.accept(bridgeWriter)
            bridge.writeBytes(bridgeWriter.toByteArray())
        }
    }
}

val exportedStreamBridgesDir = layout.buildDirectory.dir("stream-bridges")

fun readStrippedClassNode(bytes: ByteArray): org.objectweb.asm.tree.ClassNode {
    val node = org.objectweb.asm.tree.ClassNode(org.objectweb.asm.Opcodes.ASM9)
    org.objectweb.asm.ClassReader(bytes).accept(node, org.objectweb.asm.ClassReader.SKIP_DEBUG)
    node.sourceFile = null
    node.sourceDebug = null
    return node
}

fun exportStreamBridgeClass(bytes: ByteArray, internalName: String, version: Int): ByteArray {
    val node = readStrippedClassNode(bytes)
    if (node.innerClasses.isNotEmpty() || node.nestMembers != null || node.nestHostClass != null) {
        throw GradleException("Nested stream bridge classes are forbidden: $internalName")
    }
    val originalName = node.name
    node.name = internalName
    node.version = version
    val writer = org.objectweb.asm.ClassWriter(0)
    val remapper = org.objectweb.asm.commons.ClassRemapper(
        writer,
        org.objectweb.asm.commons.SimpleRemapper(org.objectweb.asm.Opcodes.ASM9, mapOf(originalName to internalName)),
    )
    node.accept(remapper)
    return writer.toByteArray()
}

val exportedSlimJnaDir = layout.buildDirectory.dir("slim-jna")

val exportSlimJnaAssets by tasks.registering {
    group = "distribution"
    description = "Exports deterministic single-platform slimmed JNA 5.13.0 JARs for java.jna"
    val outputDirectory = providers.gradleProperty("slimJnaOut").map { file(it) }
        .orElse(exportedSlimJnaDir.map { it.asFile })
    inputs.files(configurations.runtimeClasspath)
    outputs.dir(outputDirectory)
    doLast {
        val jnaJar = configurations.runtimeClasspath.get().files
            .firstOrNull { it.name.startsWith("jna-") && !it.name.startsWith("jna-platform-") && it.extension == "jar" }
            ?: throw GradleException("Could not find locked jna-*.jar on runtimeClasspath")
        val targetPlatforms = listOf(
            "linux-x86-64",
            "linux-aarch64",
            "linux-x86",
            "darwin-aarch64",
            "darwin-x86-64",
            "win32-x86-64",
            "win32-x86",
            "win32-aarch64",
        )
        val outDir = outputDirectory.get()
        outDir.mkdirs()
        ZipFile(jnaJar).use { zf ->
            val allEntries = zf.entries().toList().filter { !it.isDirectory }.sortedBy { it.name }
            for (platform in targetPlatforms) {
                val nativePrefix = "com/sun/jna/$platform/"
                val matched = allEntries.filter { entry ->
                    entry.name == "META-INF/MANIFEST.MF" ||
                        entry.name.startsWith(nativePrefix) ||
                        (entry.name.startsWith("com/sun/jna/") &&
                            !entry.name.contains("jnidispatch") &&
                            (entry.name.endsWith(".class") || entry.name.endsWith(".properties")))
                }
                val hasNative = matched.any { it.name.startsWith(nativePrefix) && it.name.contains("jnidispatch") }
                if (!hasNative) {
                    throw GradleException("Missing jnidispatch native entry for platform $platform in ${jnaJar.name}")
                }
                val destJar = File(outDir, "jna-$platform.jar")
                ZipOutputStream(destJar.outputStream().buffered()).use { zos ->
                    zos.setLevel(Deflater.BEST_COMPRESSION)
                    for (src in matched) {
                        val dst = ZipEntry(src.name)
                        dst.time = 0L
                        dst.extra = null
                        zos.putNextEntry(dst)
                        zf.getInputStream(src).use { ins -> ins.copyTo(zos) }
                        zos.closeEntry()
                    }
                }
            }
        }
    }
}

val exportStreamBridges by tasks.registering {
    group = "distribution"
    description = "Exports single-class Java Servlet, Jakarta Servlet, WebFlux and Netty stream bridges"
    dependsOn(tasks.named("compileJava"))
    val outputDirectory = providers.gradleProperty("streamBridgeOut").map { file(it) }
        .orElse(exportedStreamBridgesDir.map { it.asFile })
    inputs.files(
        "build/classes/java/main/com/noone/javagen/bridge/NoOneServletStreamBridge.class",
        "build/classes/java/main/com/noone/javagen/bridge/NoOneServletStreamBridge_j8.class",
        "build/classes/java/main/com/noone/javagen/bridge/NoOneWebFluxStreamBridge.class",
        "build/classes/java/main/com/noone/javagen/bridge/NoOneNettyStreamBridge.class",
    )
    outputs.dir(outputDirectory)
    doLast {
        val classesDir = tasks.named<JavaCompile>("compileJava").get().destinationDirectory.get().asFile
        val bridgeDir = File(classesDir, "com/noone/javagen/bridge")
        val compiled = bridgeDir.listFiles { file -> file.isFile && file.extension == "class" }
            ?.map { it.name }?.toSet() ?: emptySet()
        val expected = setOf(
            "NoOneServletStreamBridge.class",
            "NoOneServletStreamBridge_j8.class",
            "NoOneWebFluxStreamBridge.class",
            "NoOneNettyStreamBridge.class",
        )
        if (compiled != expected) throw GradleException("Unexpected stream bridge class files: $compiled")
        val servlet = exportStreamBridgeClass(
            File(bridgeDir, "NoOneServletStreamBridge.class").readBytes(),
            "ServletStreamBridge",
            org.objectweb.asm.Opcodes.V1_6,
        )
        val servletJ8 = exportStreamBridgeClass(
            File(bridgeDir, "NoOneServletStreamBridge_j8.class").readBytes(),
            "ServletStreamBridge_j8",
            org.objectweb.asm.Opcodes.V1_8,
        )
        val jakartaWriter = org.objectweb.asm.ClassWriter(0)
        val remapper = org.objectweb.asm.commons.ClassRemapper(
            jakartaWriter,
            object : org.objectweb.asm.commons.Remapper(org.objectweb.asm.Opcodes.ASM9) {
                override fun map(internalName: String): String {
                    if (internalName.startsWith("javax/servlet/")) {
                        return "jakarta/servlet/" + internalName.removePrefix("javax/servlet/")
                    }
                    if (internalName.startsWith("javax/websocket/")) {
                        return "jakarta/websocket/" + internalName.removePrefix("javax/websocket/")
                    }
                    if (internalName == "ServletStreamBridge_j8") return "JakartaServletStreamBridge"
                    return internalName
                }

                override fun mapValue(value: Any?): Any? {
                    if (value is String) {
                        return value
                            .replace("javax/servlet/", "jakarta/servlet/")
                            .replace("javax.servlet.", "jakarta.servlet.")
                            .replace("javax/websocket/", "jakarta/websocket/")
                            .replace("javax.websocket.", "jakarta.websocket.")
                    }
                    return super.mapValue(value)
                }
            },
        )
        val jakartaNode = readStrippedClassNode(servletJ8)
        jakartaNode.accept(remapper)
        val jakarta = jakartaWriter.toByteArray()
        val exported = linkedMapOf(
            "ServletStreamBridge.class" to servlet,
            "ServletStreamBridge_j8.class" to servletJ8,
            "JakartaServletStreamBridge.class" to jakarta,
            "WebFluxStreamBridge.class" to exportStreamBridgeClass(
                File(bridgeDir, "NoOneWebFluxStreamBridge.class").readBytes(),
                "WebFluxStreamBridge",
                org.objectweb.asm.Opcodes.V1_8,
            ),
            "NettyStreamBridge.class" to exportStreamBridgeClass(
                File(bridgeDir, "NoOneNettyStreamBridge.class").readBytes(),
                "NettyStreamBridge",
                org.objectweb.asm.Opcodes.V1_8,
            ),
        )
        val out = outputDirectory.get()
        out.mkdirs()
        out.listFiles()?.forEach { existing ->
            if (existing.name.endsWith(".class") && !exported.containsKey(existing.name)) {
                throw GradleException("Unexpected stream bridge output: ${existing.absolutePath}")
            }
        }
        for ((name, bytes) in exported) {
            val node = org.objectweb.asm.tree.ClassNode(org.objectweb.asm.Opcodes.ASM9)
            org.objectweb.asm.ClassReader(bytes).accept(node, 0)
            val expectedName = name.removeSuffix(".class")
            val expectedMajor = if (name == "ServletStreamBridge.class") 50 else 52
            if (node.name != expectedName || node.version != expectedMajor || node.innerClasses.isNotEmpty()) {
                throw GradleException("Invalid single-class stream bridge export: $name")
            }
            val reader = org.objectweb.asm.ClassReader(bytes)
            for (index in 1 until reader.itemCount) {
                val offset = reader.getItem(index)
                if (offset <= 0 || (bytes[offset - 1].toInt() and 0xff) != 1) continue
                val value = String(bytes, offset + 2, reader.readUnsignedShort(offset), Charsets.UTF_8)
                if (value.contains("com/noone/javagen/")) {
                    throw GradleException("Stream bridge is not self-contained: $name references $value")
                }
                if (value.contains("noone", ignoreCase = true)) {
                    throw GradleException("Stream bridge leaks product identifier: $name contains $value")
                }
                if (name == "ServletStreamBridge.class" && (
                        value.contains("jakarta/servlet/") || value.contains("reactor/") ||
                            value.contains("io/netty/") || value.contains("org/springframework/web/server/"))) {
                    throw GradleException("Servlet stream bridge has incompatible dependency: $value")
                }
                if (name == "JakartaServletStreamBridge.class" && (
                        value.contains("javax/servlet/") || value.contains("javax.servlet.") ||
                            value.contains("javax/websocket/") || value.contains("javax.websocket."))) {
                    throw GradleException("Jakarta stream bridge retains javax reference: $value")
                }
            }
            File(out, name).writeBytes(bytes)
        }
    }
}

tasks.register<JavaCompile>("compileConnectorFixtures") {
    source = fileTree("src/test/java") {
        include("com/noone/javagen/adapter/AdapterTestConnector.java")
    }
    classpath = files()
    destinationDirectory.set(layout.buildDirectory.dir("classes/connectorFixtures"))
    options.release.set(8)
}

tasks.named("processTestResources") {
    dependsOn("compileConnectorFixtures", "exportStreamBridges")
}

tasks.test {
    useJUnitPlatform()
    exclude("com/noone/javagen/adapter/NoOneNettyStreamRegressionTest*")
    exclude("com/noone/javagen/adapter/NoOneWebFluxGrpcRegressionTest*")
    jvmArgs(
        "--add-exports", "java.xml/com.sun.org.apache.xalan.internal.xsltc.trax=ALL-UNNAMED",
        "--add-exports", "java.xml/com.sun.org.apache.xalan.internal.xsltc.runtime=ALL-UNNAMED",
        "--add-opens", "java.xml/com.sun.org.apache.xalan.internal.xsltc=ALL-UNNAMED",
        "--add-opens", "java.base/java.util=ALL-UNNAMED",
        "--add-opens", "java.base/java.lang=ALL-UNNAMED",
    )
}

configurations.named("nettyLatestTestRuntimeClasspath") {
    val latestModules = setOf("reactor-netty-http", "reactor-netty-core")
    resolutionStrategy.eachDependency {
        if (requested.group == "io.projectreactor.netty" && requested.name in latestModules) {
            useVersion("1.1.25")
        }
    }
}

val nettyLatestTest = tasks.register<Test>("nettyLatestTest") {
    group = "verification"
    description = "Runs HTTP/2 integration tests with Reactor Netty 1.1"
    testClassesDirs = sourceSets.test.get().output.classesDirs
    classpath = sourceSets.main.get().output + sourceSets.test.get().output + configurations["nettyLatestTestRuntimeClasspath"]
    useJUnitPlatform()
    include("com/noone/javagen/adapter/NoOneNettyStreamRegressionTest*")
    include("com/noone/javagen/adapter/NoOneWebFluxGrpcRegressionTest*")
    jvmArgs(
        "--add-exports", "java.xml/com.sun.org.apache.xalan.internal.xsltc.trax=ALL-UNNAMED",
        "--add-exports", "java.xml/com.sun.org.apache.xalan.internal.xsltc.runtime=ALL-UNNAMED",
        "--add-opens", "java.xml/com.sun.org.apache.xalan.internal.xsltc=ALL-UNNAMED",
        "--add-opens", "java.base/java.util=ALL-UNNAMED",
        "--add-opens", "java.base/java.lang=ALL-UNNAMED",
    )
}

tasks.check { dependsOn(nettyLatestTest) }
tasks.test { finalizedBy(nettyLatestTest) }

val runtimeSbom by tasks.registering(CyclonedxDirectTask::class) {
    group = "distribution"
    componentName.set("javagen-cli")
    componentVersion.set(project.version.toString())
    includeConfigs.set(listOf("runtimeClasspath"))
    includeBomSerialNumber.set(false)
    includeMetadataResolution.set(false)
    includeBuildEnvironment.set(false)
    includeLicenseText.set(true)
    jsonOutput.set(layout.buildDirectory.file("reports/sbom.json"))
    inputs.files(configurations.runtimeClasspath)
    outputs.cacheIf { false }
}

val connectorSource = file("../internal/assets/dist/NoOneConnector.class")
val generatedResourcesDir = layout.buildDirectory.dir("generated-resources")

val stageConnectorResource by tasks.registering {
    inputs.file(connectorSource)
    outputs.dir(generatedResourcesDir)
    doLast {
        if (!connectorSource.exists()) {
            throw GradleException("Missing ${connectorSource.absolutePath}; run ./scripts/build-assets.sh first")
        }
        val outDir = generatedResourcesDir.get().dir("META-INF/noone").asFile
        outDir.mkdirs()
        val bytes = connectorSource.readBytes()
        File(outDir, "NoOneConnector.class").writeBytes(bytes)
        val digest = MessageDigest.getInstance("SHA-256").digest(bytes)
        val hex = digest.joinToString("") { "%02x".format(it) }
        File(outDir, "connector.sha256").writeText(hex)
    }
}

sourceSets {
    main {
        resources.srcDir(generatedResourcesDir)
    }
    test {
        resources.srcDir(layout.buildDirectory.dir("classes/connectorFixtures"))
    }
}

tasks.named("processResources") {
    dependsOn(stageConnectorResource)
}

tasks.named<Jar>("jar") {
    archiveFileName.set("javagen-cli.jar")
    isPreserveFileTimestamps = false
    isReproducibleFileOrder = true
    manifest.attributes("Main-Class" to "com.noone.javagen.Main")
    val runtimeLibs: org.gradle.api.artifacts.Configuration = configurations.runtimeClasspath.get()
    doFirst {
        val classPath = runtimeLibs.files.map { "lib/${it.name}" }.distinct().sorted().joinToString(" ")
        manifest.attributes["Class-Path"] = classPath
    }
}

tasks.register<Sync>("copyRuntimeLibs") {
    from(configurations.runtimeClasspath)
    into(layout.buildDirectory.dir("javagen-dist/lib"))
}

tasks.register<Copy>("stageDist") {
    dependsOn(tasks.named("jar"), tasks.named("copyRuntimeLibs"), tasks.named("runtimeSbom"))
    from(tasks.named<Jar>("jar").flatMap { it.archiveFile })
    from(runtimeSbom.flatMap { it.jsonOutput })
    into(layout.buildDirectory.dir("javagen-dist"))
}
