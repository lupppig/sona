pluginManagement {
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}
dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google()
        mavenCentral()
    }
}
rootProject.name = "sona-android"
// sona: the library. spike: the app that tested it on phones, its first
// user. hidden-stubs: system API classes to compile against.
include(":sona", ":spike", ":hidden-stubs")
