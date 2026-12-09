// The Android spike: the app that tested, on phones, whether Sona can
// route other apps and set their volume, and now the first user of the
// Sona library (../sona). See docs/adr/0006-android-through-a-shell-user-helper.md.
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
    buildTypes {
        // Shrunk as apps' release builds usually are, which checks the
        // library's R8 rules keep the helper working.
        release {
            isMinifyEnabled = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"))
        }
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

dependencies {
    implementation(project(":sona"))
}
