plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

// Signing material never lives in the repository: the workflow writes the
// keystore to a temporary path and exports these four variables. Without them
// the release build falls back to the debug key, which is fine for sideloading
// while testing but cannot upgrade an installed release build.
val keyStorePath: String? = System.getenv("KANJIA_KEYSTORE_FILE")

android {
    namespace = "com.lebond2021.kanjia"
    compileSdk = 34

    defaultConfig {
        applicationId = "com.lebond2021.kanjia"
        minSdk = 23
        targetSdk = 34
        versionCode = (project.findProperty("versionCode") as String?)?.toInt() ?: 1
        versionName = (project.findProperty("versionName") as String?) ?: "1.0.0"
    }

    signingConfigs {
        if (!keyStorePath.isNullOrBlank()) {
            create("release") {
                storeFile = file(keyStorePath)
                storePassword = System.getenv("KANJIA_KEYSTORE_PASSWORD")
                keyAlias = System.getenv("KANJIA_KEY_ALIAS")
                keyPassword = System.getenv("KANJIA_KEY_PASSWORD")
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            if (!keyStorePath.isNullOrBlank()) {
                signingConfig = signingConfigs.getByName("release")
            }
        }
        debug {
            applicationIdSuffix = ".debug"
            versionNameSuffix = "-debug"
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    kotlinOptions {
        jvmTarget = "17"
    }

    buildFeatures {
        buildConfig = true
    }

    packaging {
        resources.excludes += setOf("META-INF/*.kotlin_module", "META-INF/DEPENDENCIES")
    }
}

dependencies {
    implementation("androidx.security:security-crypto:1.1.0-alpha06")
    implementation("androidx.media3:media3-exoplayer:1.4.1")
    implementation("androidx.media3:media3-exoplayer-hls:1.4.1")
    implementation("androidx.media3:media3-ui:1.4.1")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    testImplementation("junit:junit:4.13.2")
}
