plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

// Signature : clé fournie par la construction (variables KINORIA_TV_KEYSTORE et KINORIA_TV_PASSWORD), toujours la même
// pour que les mises à jour s'installent par-dessus. Sans elle (construction locale), clé de débogage.
val keystore = System.getenv("KINORIA_TV_KEYSTORE")?.takeIf { it.isNotBlank() && file(it).exists() }
val keyPassword = System.getenv("KINORIA_TV_PASSWORD") ?: ""

android {
    namespace = "app.kinoria.tv"
    compileSdk = 34

    defaultConfig {
        applicationId = "app.kinoria.tv"
        minSdk = 22
        targetSdk = 34
        versionCode = (System.getenv("KINORIA_TV_BUILD") ?: "1").toInt()
        versionName = "0.1." + (System.getenv("KINORIA_TV_BUILD") ?: "1")
    }

    signingConfigs {
        if (keystore != null) {
            create("kinoria") {
                storeFile = file(keystore)
                storeType = "pkcs12"
                storePassword = keyPassword
                keyAlias = "kinoria-tv"
                this.keyPassword = keyPassword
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
    kotlinOptions {
        jvmTarget = "17"
    }
}
