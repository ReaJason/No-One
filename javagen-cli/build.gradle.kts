import org.cyclonedx.gradle.CyclonedxDirectTask
import java.security.MessageDigest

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
}

dependencyLocking {
    lockAllConfigurations()
}

configurations.testRuntimeClasspath {
    exclude(group = "io.github.reajason", module = "memshell-party-stub-jetty")
    exclude(group = "io.github.reajason", module = "memshell-party-stub-tomcat")
}

val memshellPartyVersion = "3.3.1"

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
    implementation("io.github.reajason:memshell-party-server-struts2")
    implementation("io.github.reajason:memshell-party-packer")
    implementation("com.google.code.gson:gson:2.11.0")

    compileOnly("javax.servlet:javax.servlet-api:3.1.0")
    compileOnly("org.apache.tomcat:tomcat-catalina:9.0.98")
    compileOnly("org.eclipse.jetty:jetty-server:9.4.54.v20240208")
    compileOnly("org.springframework:spring-webmvc:5.3.39")
    compileOnly("org.springframework:spring-webflux:5.3.39")
    compileOnly("io.projectreactor:reactor-core:3.5.20")
    compileOnly("io.netty:netty-codec-http:4.1.115.Final")

    testImplementation("org.junit.jupiter:junit-jupiter:5.11.4")
    testRuntimeOnly("org.junit.platform:junit-platform-launcher")
    testImplementation("javax.servlet:javax.servlet-api:3.1.0")
    testImplementation("jakarta.servlet:jakarta.servlet-api:6.0.0")
    testImplementation("org.apache.tomcat:tomcat-catalina:9.0.98")
    testImplementation("org.springframework:spring-webmvc:5.3.39")
    testImplementation("org.springframework:spring-webflux:5.3.39")
    testImplementation("io.projectreactor:reactor-core:3.5.20")
    testImplementation("org.apache.tomcat.embed:tomcat-embed-core:9.0.98")
    testImplementation("org.eclipse.jetty:jetty-server:9.4.54.v20240208")
    testImplementation("org.eclipse.jetty:jetty-servlet:9.4.54.v20240208")
    testImplementation("io.undertow:undertow-servlet:2.2.20.Final")
}

application {
    mainClass.set("com.noone.javagen.Main")
}

tasks.withType<JavaCompile>().configureEach {
    options.encoding = "UTF-8"
}

tasks.named<JavaCompile>("compileJava") {
    // Compile adapters for Java 8 bytecode compatibility when relocated to Java 6/8/17+
    options.release.set(8)
}

tasks.test {
    useJUnitPlatform()
    jvmArgs(
        "--add-exports", "java.xml/com.sun.org.apache.xalan.internal.xsltc.trax=ALL-UNNAMED",
        "--add-exports", "java.xml/com.sun.org.apache.xalan.internal.xsltc.runtime=ALL-UNNAMED",
        "--add-opens", "java.xml/com.sun.org.apache.xalan.internal.xsltc=ALL-UNNAMED",
        "--add-opens", "java.base/java.util=ALL-UNNAMED",
        "--add-opens", "java.base/java.lang=ALL-UNNAMED",
    )
}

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
