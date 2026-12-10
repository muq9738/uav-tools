# macOS 包和签名自动更新

## 本机 macOS ARM64

用户点名 macOS 包时，在 Apple Silicon Mac 使用[应用构建说明](../../../../app/README.md)列出的 SDK。涉及 GeoTIFF 的改动需要 `gdalinfo`、`gdallocationinfo` 和 `gdalsrsinfo`，并确认 `native-orthophoto-gdal` 执行。仅需 Windows 交叉编译的原生源码缓存时，下面的原生构建也能生成该缓存和测试样本。

```bash
python3 -m unittest discover -s app/tests -p 'test_*.py'
python3 app/scripts/build.py --sdk-prefix "$(brew --prefix)" --skip-desktop
python3 app/scripts/build.py --verify-package app/dist/darwin-arm64/portable
fixture=$(python3 -c 'from pathlib import Path; print(next(Path("app/build/darwin-arm64").glob("test-data-*/texture+alpha.osgb")))')
python3 app/tests/verify_parity.py --package app/dist/darwin-arm64/portable \
  --input "$fixture" --srs ENU:31.2,121.4,10 --evidence .agents-debug/sessions/mac-release/parity
```

生成桌面 DMG 时运行 `(cd app && go tool mygo build --platform darwin/arm64)`。只读挂载 DMG，再对其中的 `.app` 运行 `python3 app/scripts/build.py --verify-package`，核对 `CFBundleShortVersionString` 和程序 `--version`，完成后卸载磁盘映像。

## 签名自动更新和本机签名

签名更新需要与 `app/mygo.json` 中 `updates.publicKey` 配对的 Ed25519 私钥。MyGo 签名的是更新归档的 SHA-256 摘要，客户端只接受用内置公钥验签通过的归档。私钥不进仓库、日志或命令参数。

本机已通过 `mygo keygen` 生成密钥，保存在 macOS 的 `~/Library/Application Support/mygo/update-keys/`（`mygo-update.key` 权限 600、`mygo-update.pub`）。先确认它与目标版本 `mygo.json` 的 `publicKey` 一致；对已安装客户端发布更新时，以**已安装那版的公钥**为准，两版公钥不同就不能复用同一条更新链。

`app/scripts/package_local_update.mjs` 从已验收的本地安装产物生成签名归档和平台清单，签名算法与 MyGo 相同，`url` 指向本标签的 Release 下载地址。它先核验包内资源清单、原生版本、bundle 版本或 Windows 文件列表，再从 `CHANGELOG.md` 取本版说明。

```bash
node app/scripts/package_local_update.mjs windows-amd64 "$windows_package"
node app/scripts/package_local_update.mjs darwin-arm64 "$mac_app"
```

`windows_package` 用 MyGo 打包过程中的安装目录（含 `.mygo-files`），`mac_app` 为 `.app`。产物写入 `app/dist/v<版本>/`。生成后逐项核对：

- 用已安装客户端的公钥对归档做 Ed25519 验签，核对清单里的 `size` 与实际字节数。
- 按更新器规则演练一次升级：归档解包后按新版本顶层条目整体替换旧条目，移走旧文件列表中新版没有的项，最后替换 `.mygo-files`。Windows 需在 Wine 中从上一版安装器开始，升级后确认 `--version`、资源清单、`--doctor` 和一次真实 OSGB 转换。
- macOS 验证更新归档内 `.app` 的哈希与签名，以及 `--version`。

## 托管构建

用户明确要求 GitHub 托管构建时，使用[Build and Release](../../../../.github/workflows/release.yml)。签名发布走版本标签构建，Windows 运行器为 `windows-2022`，macOS ARM64 为 `macos-15`，`ubuntu-24.04` 汇总 Release 资产。工作流会用构建结果覆盖同名资产，之前上传的同名更新归档和清单会被覆盖，签名密钥以 Actions secret 为准。选择这条路径前核对用户期望的安装器来源。Linux 构建目前暂停。

发布完整自动更新时，逐项核对以下结果。

- Windows x64 和 macOS ARM64 的安装器、更新归档和平台清单齐全。用**已安装版本**的公钥验证各清单列出的文件大小和 Ed25519 签名。
- 核对 `SHA256SUMS`，验证 DMG 和更新归档内的 `.app`。Windows 安装器按[本地 Wine 流程](../SKILL.md)静默安装并做真实转换。
- 确认草稿对应的提交和标签，再把此版本设为 Latest，并核对 `releases/latest/download/` 下的两个清单都返回 HTTP 200、版本与本标签一致。见[发布本机安装器](publish.md)。
