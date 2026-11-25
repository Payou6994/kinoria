// Kinoria TV : application Android (Fire TV, Android TV) qui affiche l'interface du serveur Kinoria en plein écran.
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

rootProject.name = "kinoria-tv"
include(":app")
