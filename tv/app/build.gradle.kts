import org.jetbrains.kotlin.gradle.dsl.JvmTarget

// Kotlin est intégré à AGP 9 : pas de plugin Kotlin ici (sa version est fixée dans le build.gradle.kts racine).
plugins {
    id("com.android.application")
}

// Signature : clé fournie par la construction (variables KINORIA_TV_KEYSTORE et KINORIA_TV_PASSWORD), toujours la même
// pour que les mises à jour s'installent par-dessus. Sans elle (construction locale), clé de débogage.
val keystore = System.getenv("KINORIA_TV_KEYSTORE")?.takeIf { it.isNotBlank() && file(it).exists() }
val tvPassword = System.getenv("KINORIA_TV_PASSWORD") ?: ""

android {
    namespace = "app.kinoria.tv"
    compileSdk = 36

    defaultConfig {
        applicationId = "app.kinoria.tv"
        minSdk = 23 // Android 6 : exigé par le décodeur FFmpeg de Media3 (Fire TV et Android TV récentes : bien au-dessus)
        targetSdk = 34
        versionCode = (System.getenv("KINORIA_TV_BUILD") ?: "1").toInt()
        // Nom de version : dernière version publiée (tag vX.Y.Z) et numéro de construction, ex. « 1.0.0-57 ».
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
    // Lecteur natif : MKV, HEVC, Dolby Vision, AC3 / E-AC3 / DTS via les décodeurs de la TV, sous-titres texte et image.
    implementation("androidx.media3:media3-exoplayer:1.9.4")
    implementation("androidx.media3:media3-ui:1.9.4")
    // Décodeur de son de repli (FFmpeg, construit par Jellyfin pour Media3 1.9) : TrueHD, DTS, DTS-HD… décodés en
    // multicanal quand la TV ou l'ampli ne les prend pas, au lieu d'une piste ignorée et d'un film muet.
    implementation("org.jellyfin.media3:media3-ffmpeg-decoder:1.9.0+1")
}
