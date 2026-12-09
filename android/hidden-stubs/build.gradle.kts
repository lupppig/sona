// Compile-time stand-ins for Android system APIs the spike subclasses.
// Only their shape matters: at run time the phone's own classes are used.
plugins {
    `java-library`
}
java {
    sourceCompatibility = JavaVersion.VERSION_17
    targetCompatibility = JavaVersion.VERSION_17
}
