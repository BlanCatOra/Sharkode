#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
javac -d "$tmp" Android/src/cn/sharkode/mobile/PreviewRoute.java Tests/RouteResume.java
java -ea -cp "$tmp" cn.sharkode.mobile.RouteResume
echo "Android route resume passed"
mkdir -p "$tmp/Tests/RecoveryTests"
cat > "$tmp/Package.swift" <<'PACKAGE'
// swift-tools-version: 5.9
import PackageDescription
let package = Package(name: "Recovery", platforms: [.macOS(.v13)], targets: [.testTarget(name: "RecoveryTests")])
PACKAGE
{
    echo 'import Foundation'
    sed -n '/^struct LinkError:/,/^}/p' Shared/Protocol.swift
    echo '@MainActor'
    sed -n '/^final class RelayInputQueue {/,/^}/p' Shared/LivePreview.swift
} > "$tmp/Tests/RecoveryTests/Queue.swift"
cp Tests/RelayInputTests.swift "$tmp/Tests/RecoveryTests/"
swift test --package-path "$tmp"
