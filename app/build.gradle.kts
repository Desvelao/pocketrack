import java.util.Properties

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.ksp)
    alias(libs.plugins.hilt)
}

// App parameters: -P gradle property > environment variable > app.properties > neutral default.
val appFile = Properties().apply {
    rootProject.file("app.properties").takeIf { it.exists() }?.reader()?.use { load(it) }
}
fun appParam(key: String, default: String): String =
    (findProperty(key) as String?)
        ?: System.getenv(key)?.takeIf { it.isNotBlank() }
        ?: appFile.getProperty(key)
        ?: default

// Release signing: environment variables > keystore.properties (git-ignored) > unsigned.
val signingProps = Properties().apply {
    rootProject.file("keystore.properties").takeIf { it.exists() }?.reader()?.use { load(it) }
}
fun signing(envName: String, propName: String): String? =
    System.getenv(envName)?.takeIf { it.isNotBlank() } ?: signingProps.getProperty(propName)
val signingStoreFile = signing("SIGNING_KEYSTORE", "storeFile")

android {
    namespace = "app.mobile"
    compileSdk = 37

    defaultConfig {
        applicationId = appParam("APP_ID", "app.mobile")
        minSdk = 26
        targetSdk = 37
        versionCode = appParam("APP_VERSION_CODE", "1").toInt()
        versionName = appParam("APP_VERSION_NAME", "0.1.0")
        resValue("string", "app_name", appParam("APP_NAME", "App"))
        // Project link (for an About screen). Blank hides it.
        val appUrl = appParam("APP_URL", "").replace("\\", "\\\\").replace("\"", "\\\"")
        buildConfigField("String", "APP_URL", "\"$appUrl\"")
    }

    signingConfigs {
        if (signingStoreFile != null) {
            create("release") {
                storeFile = rootProject.file(signingStoreFile)
                storePassword = signing("SIGNING_STORE_PASSWORD", "storePassword")
                keyAlias = signing("SIGNING_KEY_ALIAS", "keyAlias")
                keyPassword = signing("SIGNING_KEY_PASSWORD", "keyPassword")
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            signingConfig = signingConfigs.findByName("release")
        }
    }

    buildFeatures {
        compose = true
        resValues = true
        buildConfig = true
    }

    // The agent for Termux, built by `make agent`. Release builds only carry the one for phones.
    sourceSets {
        getByName("main").assets.directories.add(rootProject.file("agent/dist/assets/main").path)
        getByName("debug").assets.directories.add(rootProject.file("agent/dist/assets/debug").path)
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

kotlin {
    jvmToolchain(17)
}

// A release build without signing details would silently produce an unsigned artifact; refuse instead.
gradle.taskGraph.whenReady {
    val releaseRequested = allTasks.any { it.path == ":app:assembleRelease" || it.path == ":app:bundleRelease" }
    if (releaseRequested && signingStoreFile == null) {
        throw GradleException(
            "Release signing is not configured: set SIGNING_KEYSTORE (+ SIGNING_STORE_PASSWORD, " +
                "SIGNING_KEY_ALIAS, SIGNING_KEY_PASSWORD) or create keystore.properties.",
        )
    }
}

// An app without the agent would build, but could not set up any phone.
gradle.taskGraph.whenReady {
    val packaging = allTasks.any { it.path.matches(Regex(":app:(package|bundle)(Debug|Release).*")) }
    if (packaging && !rootProject.file("agent/dist/assets/main/agent-arm64-v8a").exists()) {
        throw GradleException("The agent is missing: run `make agent` first (make dev, install and release do it).")
    }
}

/**
 * Writes the licences of the libraries and fonts that the app carries into its assets. It reads them from the published
 * description of each library, and stops the build at a licence whose text is not here yet.
 */
abstract class LicenceNotices : DefaultTask() {
    /** "group:name:version|licence name|..." for each library. */
    @get:Input abstract val libraries: ListProperty<String>

    /** docs/licenses, with a text for each licence. */
    @get:InputDirectory abstract val texts: DirectoryProperty

    @get:OutputDirectory abstract val folder: DirectoryProperty

    @TaskAction
    fun write() {
        val known = mapOf("Apache" to "Apache-2.0.txt", "BSD" to "BSD-3-Clause-protobuf.txt")
        val used = sortedSetOf("Nunito-OFL.txt", "Fredoka-OFL.txt")
        val list = libraries.get().sorted().map { line ->
            val (library, licences) = line.split('|', limit = 2)
            val file = known.entries.find { licences.contains(it.key, ignoreCase = true) }?.value
                ?: throw GradleException("$library has the licence '$licences': add its text to docs/licenses and to LicenceNotices")
            used += file
            "$library: $licences"
        }
        val text = list.joinToString("\n") + used.joinToString("") { "\n\n\n$it\n\n" + texts.file(it).get().asFile.readText() }
        folder.file("notices.txt").get().asFile.writeText(text)
    }
}

/** The licence names in the description of a library, or in that of its parent. */
fun licencesOf(library: String): List<String> {
    val pom = configurations.detachedConfiguration(dependencies.create("$library@pom")).singleFile
    val root = javax.xml.parsers.DocumentBuilderFactory.newInstance().newDocumentBuilder().parse(pom).documentElement
    fun org.w3c.dom.Element.all(tag: String) = getElementsByTagName(tag).let { found -> (0 until found.length).map { found.item(it) as org.w3c.dom.Element } }
    val own = root.all("license").flatMap { it.all("name") }.map { it.textContent.trim() }
    val parent = root.all("parent").firstOrNull() ?: return own
    return own.ifEmpty { licencesOf(listOf("groupId", "artifactId", "version").joinToString(":") { parent.all(it).first().textContent.trim() }) }
}

androidComponents {
    onVariants { variant ->
        val notices = tasks.register<LicenceNotices>("${variant.name}LicenceNotices") {
            // What a release carries, also for debug builds: their tools are not published.
            libraries.set(provider {
                configurations.getByName("releaseRuntimeClasspath").incoming.resolutionResult.allComponents
                    .mapNotNull { it.id as? org.gradle.api.artifacts.component.ModuleComponentIdentifier }
                    .map { "${it.group}:${it.module}:${it.version}" }
                    .map { "$it|" + licencesOf(it).joinToString(", ") }
            })
            texts.set(rootProject.layout.projectDirectory.dir("docs/licenses"))
        }
        variant.sources.assets?.addGeneratedSourceDirectory(notices, LicenceNotices::folder)
    }
}

dependencies {
    implementation(project(":core"))
    implementation(platform(libs.compose.bom))
    implementation(libs.compose.ui)
    implementation(libs.compose.foundation)
    implementation(libs.compose.material3)
    implementation(libs.compose.ui.tooling.preview)
    debugImplementation(libs.compose.ui.tooling)
    implementation(libs.activity.compose)
    implementation(libs.appcompat)
    implementation(libs.datastore.preferences)
    implementation(libs.lifecycle.viewmodel.compose)
    implementation(libs.lifecycle.runtime.compose)
    implementation(libs.navigation.compose)
    implementation(libs.hilt.android)
    implementation(libs.hilt.navigation.compose)
    ksp(libs.hilt.compiler)
    testImplementation(libs.junit)
    testImplementation(libs.coroutines.test)
}
