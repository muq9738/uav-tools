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

## 签名自动更新和托管构建

签名更新需要与 `app/mygo.json` 中 `updates.publicKey` 配对的 `MYGO_UPDATER_PRIVATE_KEY`。MyGo 签名的是更新归档的 SHA-256 摘要。当前仓库的托管签名密钥通过 Actions secret 提供。使用本地签名环境时只向打包进程注入密钥，日志和应用链接参数均保持无密钥。

用户明确要求 GitHub 托管构建时，使用[Build and Release](../../../../.github/workflows/release.yml)。完整签名发布走版本标签构建，Windows 运行器为 `windows-2022`，macOS ARM64 为 `macos-15`，`ubuntu-24.04` 汇总 Release 资产。工作流会用构建结果覆盖同名资产。选择这条路径前核对用户期望的安装器来源。Linux 构建目前暂停。

发布完整自动更新时，逐项核对以下结果。

- Windows x64 和 macOS ARM64 的安装器、更新归档和平台清单齐全。用配置公钥验证各清单列出的文件大小和 Ed25519 签名。
- 核对 `SHA256SUMS`，验证 DMG 和更新归档内的 `.app`。Windows 安装器按[本地 Wine 流程](../SKILL.md)静默安装并做真实转换。
- 确认草稿对应的提交和标签，再将此完整版本标为 Latest。`update-windows-amd64.json` 与 `update-darwin-arm64.json` 的 `releases/latest/download/` 地址均应返回 HTTP 200，清单版本与发布标签一致。
