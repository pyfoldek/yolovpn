plugins {
    alias(libs.plugins.android.library)
    alias(libs.plugins.kotlin.compose)
}
kotlin { jvmToolchain(17) }
android {
    namespace = "org.pyfold.yolovpn.design"
    compileSdk = 37
    defaultConfig { minSdk = 29 }
    buildFeatures { compose = true }
}
dependencies {
    api(platform(libs.compose.bom))
    api(libs.compose.foundation)
    api(libs.compose.material3)
    api(libs.shapes)
    implementation(libs.core)
    testImplementation(libs.junit)
}
