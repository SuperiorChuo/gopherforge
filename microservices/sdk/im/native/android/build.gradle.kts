plugins {
    kotlin("jvm") version "2.0.21"
}

group = "com.gopherforge.im"
version = "1.0.0"

repositories {
    mavenCentral()
}

dependencies {
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    implementation("org.json:json:20240303")
}
