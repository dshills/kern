#!/usr/bin/env bash
# Sourced by native kit packaging and qualification. Keep this selection
# local to the build, without changing xcode-select or the recipient's SDK.
if [[ $(uname -s) == Darwin && $1 != devel ]]; then
    developer=${DEVELOPER_DIR:-$(/usr/bin/xcode-select -p 2>/dev/null || true)}
    if [[ $developer == *.app ]]; then developer="$developer/Contents/Developer"; fi
    if [[ ! -d $developer/Platforms/MacOSX.platform && -z ${DEVELOPER_DIR:-} ]]; then
        developer=/Applications/Xcode.app/Contents/Developer
    fi
    sdk="$developer/Platforms/MacOSX.platform/Developer/SDKs/MacOSX.sdk"
    if [[ ! -d $sdk || ! -x $developer/Toolchains/XcodeDefault.xctoolchain/usr/bin/clang ]]; then
        echo 'Native macOS releases require full Xcode. Set DEVELOPER_DIR to its Contents/Developer directory.' >&2
        exit 1
    fi
    # Use the same driver path as a default Xcode installation. The
    # runtime cache validates both the driver and the underlying cc1.
    export DEVELOPER_DIR="$developer" SDKROOT="$sdk" PATH="/usr/bin:$PATH"
fi
