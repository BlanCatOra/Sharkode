#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
d="$PWD/build/pilot-live"
src="Experiments/Pilot/Tasks"
mkdir -p "$d"
clang -fobjc-arc -fmodules -mmacosx-version-min=14.0 -I"$d" -c "$src/NotesBridge.m" -o "$d/bridge.o"
swiftc -swift-version 5 -target "$(uname -m)-apple-macos14.0" -parse-as-library \
  -import-objc-header "$src/NotesBridge.h" -framework ScriptingBridge "$d/bridge.o" \
  Experiments/Pilot/Model.swift "$src"/*.swift -D PILOT_LIVE -D PILOT_HOST \
  -F ThirdParty -Xlinker -rpath -Xlinker "$PWD/ThirdParty" Shared/*.swift \
  Experiments/Pilot/WindowLab/WindowSupport.swift Mac/Pilot/*.swift -D PILOT_TEST \
  Tests/Pilot/{ConversationCheck,SpeechCheck,DesktopCheck,VisualTrial,LiveCheck}.swift -o "$d/check"
