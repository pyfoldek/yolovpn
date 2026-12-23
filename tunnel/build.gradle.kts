plugins {
    alias(libs.plugins.android.library)
    alias(libs.plugins.kotlin.serialization)
}
kotlin { jvmToolchain(17) }
android {
    namespace = "org.pyfold.yolovpn.tunnel"
    compileSdk = 37
    defaultConfig {
        minSdk = 29
        consumerProguardFiles("consumer-rules.pro")
    }
    buildFeatures { aidl = true }
}
dependencies {
    // built from core/ by tools/core.sh
    api(files("libs/core.jar"))
    api(libs.coroutines)
    api(libs.serialization)
    implementation(libs.core)
    testImplementation(libs.junit)
}
