import org.jetbrains.kotlin.gradle.dsl.JvmTarget

// Kotlin is built into AGP 9: no Kotlin plugin here (its version is set in the root build.gradle.kts).
plugins {
    id("com.android.application")
}

// Signing: key provided by the build (KINORIA_TV_KEYSTORE and KINORIA_TV_PASSWORD variables), always the same so that
// updates install over the previous version. Without it (local build), debug key.
val keystore = System.getenv("KINORIA_TV_KEYSTORE")?.takeIf { it.isNotBlank() && file(it).exists() }
val tvPassword = System.getenv("KINORIA_TV_PASSWORD") ?: ""

android {
    namespace = "app.kinoria.tv"
    compileSdk = 36

    defaultConfig {
        applicationId = "app.kinoria.tv"
        minSdk = 23 // Android 6: required by the Media3 FFmpeg decoder (recent Fire TV and Android TV: well above)
        targetSdk = 34
        // Version code: minutes since 2026-01-01 (KINORIA_TV_CODE, tv.yml), so that every build installs over the previous
        // one; the build number alone restarts in each workflow.
        versionCode = (System.getenv("KINORIA_TV_CODE") ?: System.getenv("KINORIA_TV_BUILD") ?: "1").toInt()
        // Version name: latest published release (vX.Y.Z tag) and build number, e.g. « 1.0.0-57 ».
        versionName = (System.getenv("KINORIA_VERSION") ?: "0.0.0") + "-" + (System.getenv("KINORIA_TV_BUILD") ?: "1")
    }

    signingConfigs {
        if (keystore != null) {
            create("kinoria") {
                storeFile = file(keystore)
                storeType = "pkcs12"
                storePassword = tvPassword
                keyAlias = "kinoria-tv"
                keyPassword = tvPassword
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            signingConfig = if (keystore != null) signingConfigs.getByName("kinoria") else signingConfigs.getByName("debug")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    lint {
        checkReleaseBuilds = false
        abortOnError = false
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(JvmTarget.JVM_17)
    }
}

dependencies {
    // Native player: MKV, HEVC, Dolby Vision, AC3 / E-AC3 / DTS through the TV decoders, text and image subtitles.
    implementation("androidx.media3:media3-exoplayer:1.9.4")
    implementation("androidx.media3:media3-ui:1.9.4")
    // Fallback audio decoder (FFmpeg, built by Jellyfin for Media3 1.9): TrueHD, DTS, DTS-HD… decoded to multichannel
    // when the TV or the amplifier does not take them, instead of a skipped track and a silent film.
    implementation("org.jellyfin.media3:media3-ffmpeg-decoder:1.9.0+1")
}
