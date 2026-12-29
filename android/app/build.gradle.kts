import java.io.File
import javax.inject.Inject

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
}

/**
 * Builds go/tsbridge into an AAR with `gomobile bind`.
 *
 * gomobile and gobind are built from the versions pinned by the tool directives in go/go.mod and put
 * first on PATH (gomobile looks gobind up on PATH). ANDROID_HOME is the SDK that AGP resolved; the NDK
 * is left to gomobile, which takes ANDROID_NDK_HOME when set and otherwise the newest compatible NDK
 * under $ANDROID_HOME/ndk.
 */
abstract class GomobileBind @Inject constructor(private val execOps: ExecOperations) : DefaultTask() {
    @get:InputFiles
    @get:PathSensitive(PathSensitivity.RELATIVE)
    abstract val goSources: ConfigurableFileCollection

    @get:Internal
    abstract val goModuleDir: DirectoryProperty

    @get:Internal
    abstract val androidSdkDir: DirectoryProperty

    @get:Input
    abstract val bindArgs: ListProperty<String>

    @get:Internal
    abstract val toolsDir: DirectoryProperty

    @get:OutputDirectory
    abstract val outputDir: DirectoryProperty

    @get:Internal
    val aar: Provider<RegularFile> get() = outputDir.file("tsbridge.aar")

    @TaskAction
    fun bind() {
        val goDir = goModuleDir.get().asFile
        val tools = toolsDir.get().asFile
        val path = listOfNotNull(tools.absolutePath, System.getenv("PATH")).joinToString(File.pathSeparator)

        execOps.exec {
            workingDir = goDir
            environment("PATH", path)
            commandLine("go", "build", "-o", tools.absolutePath + File.separator,
                "golang.org/x/mobile/cmd/gomobile", "golang.org/x/mobile/cmd/gobind")
        }
        execOps.exec {
            workingDir = goDir
            environment("PATH", path)
            environment("ANDROID_HOME", androidSdkDir.get().asFile.absolutePath)
            commandLine(listOf(File(tools, "gomobile").absolutePath, "bind") + bindArgs.get() +
                listOf("-o", aar.get().asFile.absolutePath, "./tsbridge"))
        }
    }
}

val goModule = rootProject.layout.projectDirectory.dir("../go")

val buildTsbridgeAar = tasks.register<GomobileBind>("buildTsbridgeAar") {
    goSources.from(
        fileTree(goModule) {
            include("**/*.go", "go.mod", "go.sum")
        },
    )
    goModuleDir.set(goModule)
    androidSdkDir.set(androidComponents.sdkComponents.sdkDirectory)
    bindArgs.set(
        listOf(
            "-target=android/arm",
            "-androidapi=30",
            "-tags=ts_omit_logtail",
            "-trimpath",
            // The Go linker strips the symbol table and DWARF, so AGP does not need an NDK to strip libgojni.so.
            "-ldflags=-s -w",
            "-javapkg=io.github.geniusjunp.tailwatch",
        ),
    )
    toolsDir.set(layout.buildDirectory.dir("gomobile-tools"))
    outputDir.set(layout.buildDirectory.dir("generated/tsbridge"))
}

android {
    namespace = "io.github.geniusjunp.tailwatch"
    compileSdk {
        version = release(37) {
            minorApiLevel = 2
        }
    }

    defaultConfig {
        applicationId = "io.github.geniusjunp.tailwatch"
        minSdk = 30
        // 仕様補完: API 37 enables Android 17 local network protection, which would require
        // ACCESS_LOCAL_NETWORK for tsnet's LAN direct paths; stay on 36 until that is handled.
        targetSdk = 36
        versionCode = 2
        versionName = "0.3.0"

        ndk {
            abiFilters += listOf("armeabi-v7a")
        }
    }

    buildFeatures {
        compose = true
    }

    buildTypes {
        release {
            isDebuggable = false
            isMinifyEnabled = false
            // The release build is signed with the local Android debug keystore (~/.android/debug.keystore),
            // so it is for sideloading only: builds from another machine carry a different signature and
            // cannot update an existing install.
            signingConfig = signingConfigs.getByName("debug")
        }
    }

    packaging {
        jniLibs {
            // Every .so is prebuilt and already stripped (libgojni.so by the Go linker, the rest by their
            // AARs), and the project pins no NDK for AGP to strip with.
            keepDebugSymbols += "**/*.so"
        }
    }

    lint {
        // Wear OS only; ChromeOS ABI coverage does not apply.
        disable += "ChromeOsAbiSupport"
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

dependencies {
    implementation(files(buildTsbridgeAar.flatMap { it.aar }))

    implementation("androidx.activity:activity-compose:1.13.1")
    implementation("androidx.core:core-ktx:1.20.0")
    implementation("androidx.lifecycle:lifecycle-service:2.11.1")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.11.1")
    implementation("androidx.wear.compose:compose-material3:1.7.2")
    implementation("androidx.wear.compose:compose-foundation:1.7.2")
    implementation("androidx.wear.compose:compose-ui-tooling:1.7.2")
    implementation("androidx.wear:wear-ongoing:1.1.1")
    // The BOM aligns every androidx.compose.* artifact, including those wear compose pulls in transitively.
    implementation(platform("androidx.compose:compose-bom:2026.12.00"))
    implementation("androidx.compose.ui:ui-tooling-preview")
    debugImplementation("androidx.compose.ui:ui-tooling")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-core:1.11.0")
}
