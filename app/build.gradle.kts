plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
}
kotlin { jvmToolchain(17) }
android {
    namespace = "org.pyfold.yolovpn"
    compileSdk = 37
    defaultConfig {
        applicationId = "org.pyfold.yolovpn"
        minSdk = 29
        targetSdk = 36
        versionCode = 12
        versionName = "0.7.0"
    }
    val keystore = System.getenv("YOLOVPN_KEYSTORE")
    if (!keystore.isNullOrEmpty()) {
        signingConfigs {
            create("release") {
                storeFile = file(keystore)
                storePassword = System.getenv("YOLOVPN_KEYSTORE_PASSWORD")
                keyAlias = "yolovpn"
                keyPassword = System.getenv("YOLOVPN_KEYSTORE_PASSWORD")
            }
        }
    }
    buildTypes {
        release {
            signingConfig = signingConfigs.findByName("release") ?: signingConfigs.getByName("debug")
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"))
        }
    }
    buildFeatures { compose = true }
    packaging.jniLibs.useLegacyPackaging = true
    androidResources.noCompress += "gz"
    testOptions.unitTests.isIncludeAndroidResources = true
}
dependencies {
    implementation(project(":design"))
    implementation(project(":tunnel"))
    implementation(libs.activity)
    implementation(libs.core)
    implementation(libs.lifecycle)
    implementation(libs.lifecycle.viewmodel)
    implementation(libs.zxing)
    implementation(libs.scanner)
    testImplementation(libs.junit)
    testImplementation(libs.robolectric)
    testImplementation(libs.compose.test)
    debugImplementation(libs.compose.test.manifest)
}
