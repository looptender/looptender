// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "KeepgoingMenu",
    platforms: [.macOS(.v13)],
    products: [
        .executable(name: "KeepgoingMenu", targets: ["KeepgoingMenu"]),
        .executable(name: "looptender-presence", targets: ["LooptenderPresence"])
    ],
    targets: [
        .target(name: "KeepgoingMenuCore"),
        .executableTarget(name: "KeepgoingMenu", dependencies: ["KeepgoingMenuCore"]),
        // The Touch ID or password check for granting a local claim. No
        // dependencies: it is signed and pinned on its own (docs/presence-helper.md).
        .executableTarget(name: "LooptenderPresence"),
        .testTarget(name: "KeepgoingMenuCoreTests", dependencies: ["KeepgoingMenuCore"])
    ]
)
