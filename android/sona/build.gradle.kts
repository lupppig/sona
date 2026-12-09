// Sona for Android: routes other apps to output devices and sets their
// volume and mute, through a helper built into the host app that runs as
// the shell user. See docs/adr/0006-android-through-a-shell-user-helper.md.
plugins {
    id("com.android.library")
}

android {
    namespace = "io.github.lupppig.sona"
    compileSdk = 37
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

dependencies {
    // System API classes to compile against; the phone provides them.
    compileOnly(project(":hidden-stubs"))
    testImplementation("junit:junit:4.13.2")
    // A real org.json for unit tests: android.jar's is a stub.
    testImplementation("org.json:json:20250517")
}
