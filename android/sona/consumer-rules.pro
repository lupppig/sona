# Applied to apps that use Sona and shrink their code with R8.

# The helper is started by name with app_process, from the app's APK.
-keep class io.github.lupppig.sona.helper.HelperMain {
    public static void main(java.lang.String[]);
}
# SharedFocus overrides methods of a system class R8 can't see, so it
# mustn't rename them.
-keep class io.github.lupppig.sona.helper.SharedFocus { *; }
# System API classes that exist on phones but not in the SDK's android.jar.
-dontwarn android.media.audiopolicy.**
-dontwarn android.media.AudioFocusInfo

# The Go router's binding: Go calls into these classes through JNI.
-keep class go.** { *; }
-keep class io.github.lupppig.sona.mobile.** { *; }
