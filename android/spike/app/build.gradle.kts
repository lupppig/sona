// The Android spike: tests, on a phone, whether Sona can route and set
// the volume of other apps through Shizuku. See docs/ANDROID_PLAN.md.
// Throwaway code: the real app will be built on its findings.
plugins {
    id("com.android.application")
}

android {
    namespace = "com.sona.spike"
    compileSdk = 36
    defaultConfig {
        applicationId = "com.sona.spike"
        // MODIFY_AUDIO_ROUTING is the shell user's from Android 13.
        minSdk = 33
        targetSdk = 36
        versionCode = 1
        versionName = "spike"
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

dependencies {
    implementation("dev.rikka.shizuku:api:13.1.5")
    implementation("dev.rikka.shizuku:provider:13.1.5")
    // The audio policy classes are system APIs, reached by reflection.
    implementation("org.lsposed.hiddenapibypass:hiddenapibypass:6.1")
}
