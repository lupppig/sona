// The Android spike: tests, on a phone, whether Sona can route and set
// the volume of other apps from a helper running as the shell user. See docs/ANDROID_PLAN.md.
// Throwaway code: the real app will be built on its findings.
plugins {
    id("com.android.application")
}

android {
    namespace = "com.sona.spike"
    compileSdk = 37
    defaultConfig {
        applicationId = "com.sona.spike"
        // MODIFY_AUDIO_ROUTING is the shell user's from Android 13.
        minSdk = 33
        targetSdk = 37
        versionCode = 1
        versionName = "spike"
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

dependencies {
    // System API classes to compile against; the phone provides them.
    compileOnly(project(":hidden-stubs"))
}
