// Sona for Android: routes other apps to output devices and sets their
// volume and mute, through a helper built into the host app that runs as
// the shell user. See docs/adr/0006-android-through-a-shell-user-helper.md.
//
// The router is Go (platform/android), built with gomobile from the
// binding in ../mobile; this library adds the helper, which is Java
// because Android's audio routing exists only in its Java framework.
// Building it needs Go and the NDK below.
plugins {
    id("com.android.library")
}

android {
    namespace = "io.github.lupppig.sona"
    compileSdk = 37
    ndkVersion = "28.2.13676358"
    defaultConfig {
        // MODIFY_AUDIO_ROUTING is the shell user's from Android 13.
        minSdk = 33
        consumerProguardFiles("consumer-rules.pro")
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

val repo = rootDir.parentFile
val sdk = androidComponents.sdkComponents
val goModule = rootDir.resolve("mobile")
val gomobile = layout.buildDirectory.dir("gomobile")

// gomobile and gobind are built from the versions ../mobile/go.mod pins.
val bindGo by tasks.registering(Exec::class) {
    description = "Builds the Go router for Android with gomobile"
    inputs.files(
        fileTree(repo) {
            include("go.mod", "*.go", "internal/**/*.go", "platform/android/**/*.go")
            exclude("**/*_test.go")
        },
        fileTree(goModule) { include("go.mod", "go.sum", "*.go") },
        fileTree(rootDir.resolve("wireless")) { include("go.mod", "go.sum", "*.go"); exclude("*_test.go") },
    )
    inputs.property("ndk", android.ndkVersion)
    val aar = gomobile.map { it.file("sona-go.aar") }
    outputs.file(aar)
    workingDir(goModule)
    doFirst {
        val bin = gomobile.get().dir("bin").asFile
        val javaBin = File(System.getProperty("java.home"), "bin")
        environment("ANDROID_HOME", sdk.sdkDirectory.get().asFile.path)
        environment("ANDROID_NDK_HOME", sdk.ndkDirectory.get().asFile.path)
        environment("PATH", listOf(bin.path, javaBin.path, System.getenv("PATH")).joinToString(File.pathSeparator))
        commandLine(
            "sh", "-c",
            "go build -o '${bin.path}/' golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind && " +
                "gomobile bind -target=android/arm,android/arm64,android/amd64 -androidapi 33 " +
                "-javapkg io.github.lupppig.sona -ldflags='-s -w' -o '${aar.get().asFile.path}' .",
        )
    }
}

// The binding's classes and native libraries, as this library's own.
abstract class UnpackGo : DefaultTask() {
    @get:InputFile abstract val aar: RegularFileProperty
    @get:OutputFile abstract val jar: RegularFileProperty
    @get:OutputDirectory abstract val jni: DirectoryProperty
    @get:Inject abstract val fs: FileSystemOperations
    @get:Inject abstract val archives: ArchiveOperations

    @TaskAction
    fun unpack() {
        val zip = archives.zipTree(aar)
        fs.sync {
            from(zip) {
                include("jni/**")
                eachFile { path = path.removePrefix("jni/") }
            }
            includeEmptyDirs = false
            into(jni)
        }
        fs.copy {
            from(zip) { include("classes.jar") }
            into(jar.get().asFile.parentFile)
        }
    }
}
val unpackGo by tasks.registering(UnpackGo::class) {
    aar.fileProvider(bindGo.map { it.outputs.files.singleFile })
    jar.set(gomobile.map { it.file("classes.jar") })
    jni.set(gomobile.map { it.dir("jni") })
}
androidComponents.onVariants { variant ->
    variant.sources.jniLibs?.addGeneratedSourceDirectory(unpackGo, UnpackGo::jni)
}

// The helper as a jar in platform/android, where gogio finds it: a Go
// app built with gogio that imports platform/android carries the helper
// in its APK, as apps using this library do. Java 8 class files, which
// gogio's d8 takes. Run after changing the helper; CI checks it is
// current.
val helperClasses by tasks.registering(JavaCompile::class) {
    source = fileTree("src/main/java") { include("io/github/lupppig/sona/helper/*.java") }
    destinationDirectory.set(layout.buildDirectory.dir("helper/classes"))
    sourceCompatibility = "1.8"
    targetCompatibility = "1.8"
    options.compilerArgs.addAll(listOf("-Xlint:-options", "-g:source,lines"))
    options.bootstrapClasspath = files(sdk.bootClasspath)
    classpath = files(project(":hidden-stubs").tasks.named("jar"))
}
val helperJar by tasks.registering(Jar::class) {
    description = "Builds the helper as a jar for Go apps built with gogio"
    from(helperClasses) { include("**/*.class") }
    archiveFileName.set("sona-helper.jar")
    destinationDirectory.set(layout.buildDirectory.dir("helper"))
    isPreserveFileTimestamps = false
    isReproducibleFileOrder = true
}
tasks.register("updateHelperJar") {
    description = "Puts the helper's jar in platform/android"
    val from = helperJar.flatMap { it.archiveFile }
    val to = repo.resolve("platform/android/sona-helper.jar")
    inputs.file(from)
    outputs.file(to)
    doLast { from.get().asFile.copyTo(to, overwrite = true) }
}

dependencies {
    api(files(unpackGo.flatMap { it.jar }))
    // System API classes to compile against; the phone provides them.
    compileOnly(project(":hidden-stubs"))
    testImplementation("junit:junit:4.13.2")
    // A real org.json for unit tests: android.jar's is a stub.
    testImplementation("org.json:json:20250517")
}
