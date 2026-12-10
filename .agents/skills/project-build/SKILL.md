---
name: project-build
description: Build, test, package, or release this repository's Windows x64 and macOS ARM64 applications. Use when preparing a version, cross-compiling the Windows package on macOS, running Wine verification, signing updates, or publishing a GitHub release.
---

# Project builds and releases

| Platform | Build environment | Verification |
| --- | --- | --- |
| Windows x64 | Cross build on an Apple Silicon Mac with llvm-mingw, then packaged by MyGo and installed under Wine | Import closure check, resource manifest, silent install, `--version`/`--doctor`, real OSGB conversion, event-stream completeness |
| macOS ARM64 | Local Apple Silicon Mac | Native and Go tests, packaged App/CLI parity, DMG and signed update archive |
| Linux | Paused | Skip Linux builds and release artifacts until requested |

Use English for commit messages, annotated tags, workflow names, and release notes. Run the commands below from the repository root unless a command changes directories. Windows packaging is local; [Windows Build and Release](../../../.github/workflows/release.yml) is optional reference coverage, not the release path.

## Windows x64 (cross build on macOS)

Prerequisites: Xcode command line tools, CMake, Ninja, Go, Python 3, `brew install llvm makensis` (`llvm-readobj` for import checks, `makensis` for the NSIS installer), plus a `texture+alpha.osgb` fixture from a previous macOS native build.

1. Prepare the cross toolchain once per work directory. It downloads llvm-mingw, the MSYS2 clang64 SDK packages, and a macOS Wine build, then writes `windows-x64.cmake` and `entry.cmake`. Repeat runs only fill gaps and re-verify pinned digests.

   ```bash
   python3 app/scripts/fetch_windows_toolchain.py --work .agents-debug/sessions/<session>/winbuild
   ```

2. Collect the runtime base from the previous published installer. Only `bin/osgb-tiles.exe` and the app entry change between versions; DLLs, OSG plugins, FFmpeg, and licenses are reused and re-hashed.

   ```bash
   brew install sevenzip
   base=.agents-debug/sessions/<session>/windows-amd64
   mkdir -p "$base"
   7zz x -y -o"$base" app/dist/v<previous>/osgb-tiles-setup-<previous>-amd64.exe 'bin/*' 'licenses/*'
   ```

3. Cross-compile the converter, stage the runtime, refresh `bin/native-runtime.json`, and let MyGo create the installer. The script fails if the native version disagrees with `app/mygo.json` or the resource manifest does not verify.

   ```bash
   python3 app/scripts/build_windows_wine.py --work .agents-debug/sessions/<session>/winbuild --base "$base"
   ```

   The installer is copied to `app/dist/v<version>/osgb-tiles-setup-<version>-amd64.exe` and its SHA-256 is merged into `app/dist/v<version>/SHA256SUMS`. Add `--skip-native` to restage an existing build, or `--makensis PATH` when NSIS is not on `PATH`.

4. Install and exercise the package under Wine. This covers the installer, installed resources, version, converter availability, a real conversion, and the job event stream.

   ```bash
   python3 app/tests/verify_windows_wine.py \
     --installer app/dist/v<version>/osgb-tiles-setup-<version>-amd64.exe \
     --wine-root .agents-debug/sessions/<session>/winbuild
   ```

5. Limits to state in the delivery note: the cross build cannot run the Windows `ctest` suite, Wine has no WebView2 so the desktop window itself is untested, and without `MYGO_UPDATER_PRIVATE_KEY` the package ships unsigned updates. Signing an update archive requires that key in the packaging environment; MyGo checks it against `updates.publicKey` in `app/mygo.json`.

## Local macOS build

1. Check out the release commit on an Apple Silicon Mac. Install the SDK listed in the [build instructions](../../../app/README.md). For GeoTIFF changes, make `gdalinfo`, `gdallocationinfo`, and `gdalsrsinfo` available to CMake and confirm that `native-orthophoto-gdal` runs.
2. Build the native runtime and portable application, then verify the package and exercise App/CLI parity with the generated textured OSGB fixture.

   ```bash
   python3 -m unittest discover -s app/tests -p 'test_*.py'
   python3 app/scripts/build.py --sdk-prefix "$(brew --prefix)" --skip-desktop
   python3 app/scripts/build.py --verify-package app/dist/darwin-arm64/portable
   input=$(find app/build/darwin-arm64 -name 'texture+alpha.osgb' -print -quit)
   python3 app/tests/verify_parity.py --package app/dist/darwin-arm64/portable \
     --input "$input" --srs ENU:31.2,121.4,10 --evidence .agents-debug/mac-parity
   ```

   The Windows cross build reuses `app/build/*/_deps` for PROJ, Draco, and Basis sources, so run a macOS native build first.

3. Supply `MYGO_UPDATER_PRIVATE_KEY` from the local signing-key store in the build process environment. MyGo checks it against `updates.publicKey` in `app/mygo.json`. Keep publishing credentials out of application linker flags. Build the desktop app with `(cd app && go tool mygo build --platform darwin/arm64)`.
4. Mount the generated DMG read-only and extract the update tarball into a separate temporary directory. Run `python3 app/scripts/build.py --verify-package` on each enclosed `.app`. Check the bundle version and verify the archive against `update-darwin-arm64.json` and the configured public key. Detach the disk image after verification.

## Publish a version

1. Set the version in `app/mygo.json` and the Go entry point, and add the English release notes to `app/CHANGELOG.md`.
2. Run both platform tests, build the macOS DMG and the Windows installer, and record `shasum -a 256` for each artifact.
3. Commit, push `main`, and push the annotated `v<version>` tag with `git push --atomic github main refs/tags/v<version>`.
4. Create the release with both verified artifacts and `SHA256SUMS`, publish it, then confirm the public download URLs and that downloaded files match the recorded hashes.

   ```bash
   gh release create "v<version>" --verify-tag --draft --repo muq9738/uav-tools --title "v<version>" \
     --notes-file <notes> app/dist/v<version>/*
   gh release edit "v<version>" --repo muq9738/uav-tools --draft=false --latest
   ```

5. Delete or publish leftover draft releases from earlier attempts; drafts still appear at the top of the releases page for maintainers and make the newest version look out of order.
