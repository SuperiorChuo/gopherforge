// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "GopherForgeIM",
    platforms: [
        .iOS(.v15),
        .macOS(.v13),
    ],
    products: [
        .library(name: "GopherForgeIM", targets: ["GopherForgeIM"]),
    ],
    targets: [
        .target(name: "GopherForgeIM"),
    ]
)
