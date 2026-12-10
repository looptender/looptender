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
        .target(name: "LooptenderPresenceCore"),
        .executableTarget(name: "LooptenderPresence", dependencies: ["LooptenderPresenceCore"]),
        .testTarget(name: "KeepgoingMenuCoreTests", dependencies: ["KeepgoingMenuCore"]),
        .testTarget(name: "LooptenderPresenceTests", dependencies: ["LooptenderPresenceCore"])
    ]
)
