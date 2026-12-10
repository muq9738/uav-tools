---
name: project-build
description: Build and deliver this project's Windows x64 EXE locally on Apple silicon with llvm-mingw, MyGo, NSIS and Wine. Use for installer checks and GitHub Release publication, or for macOS packages and signed updates when requested.
---

# Project builds and releases

从仓库根目录执行命令。用户说「打 x64 包」「出 amd64.exe」「用 Wine」时，交付件是本机打包并在 Wine 安装验证过的 Windows 安装器。

## Windows x64 安装器

1. 读取 `app/mygo.json` 的版本。准备新版本时同步更新 `app/cmd/osgb-tiles-app/main.go` 和 `app/CHANGELOG.md` 中的英文更新记录。
2. 设置 `work` 为本机已有的 Windows 交叉工具链目录，`base` 为上一版完整的 Windows 运行时目录，`fixture` 为用于真实转换的单文件 OSGB 样本。首次准备或缺少输入时见[工具链、运行时和样本](references/windows-inputs.md)。
3. 交叉编译转换器并生成 NSIS 安装器。脚本用 Wine 运行 `--capabilities` 核对转换器版本，重建资源清单，并在本机有 `llvm-readobj` 时检查随包 DLL 导入。独立安装的 NSIS 可用 `--makensis` 指定。

```bash
version=$(python3 -c 'import json; print(json.load(open("app/mygo.json"))["version"])')
dist="app/dist/v$version"
installer="$dist/osgb-tiles-setup-$version-amd64.exe"
python3 app/scripts/build_windows_wine.py --work "$work" --base "$base"
```

4. 在新的 Wine prefix 中静默安装刚生成的 EXE。验证桌面程序、浏览器入口和转换器的 AMD64 架构、安装资源哈希、应用版本、`--doctor`、真实 OSGB 转换，以及日志序号和终态事件。

```bash
mkdir -p .agents-debug/sessions
session=$(mktemp -d .agents-debug/sessions/wine-install.XXXXXX)
python3 app/tests/verify_windows_wine.py --installer "$installer" \
  --wine-root "$work" --prefix "$session/wineprefix" --fixture "$fixture"
(cd "$dist" && shasum -a 256 -c SHA256SUMS)
```

5. 交付安装器路径、字节数、SHA-256 和 Wine 实测结果。WebView2 桌面窗口的实测环境是 Windows 桌面。

## 按请求交付

| 用户要的产物或操作 | 执行路径 |
| --- | --- |
| Windows x64 安装器 | 完成上面的本机构建和 Wine 验证 |
| 同时提交、推送、打标签、发 Release | 把已验收的本地文件发布到对应标签，核对 GitHub 资产摘要。[发布本机安装器](references/publish.md) |
| macOS ARM64 包、签名自动更新或显式指定 GitHub Actions 构建 | 读取对应的[macOS 构建与签名更新流程](references/platform-updates.md) |
