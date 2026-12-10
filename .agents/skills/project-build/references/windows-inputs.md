# Windows 构建输入

## 本机工具链

macOS ARM64 需要 Xcode 命令行工具、CMake、Ninja、Go 和 Python 3。Homebrew 的 `llvm` 提供导入核验工具，`makensis` 提供 NSIS。先查以前的构建目录和已准备好的资源。根据实际输出给 `work`、`base`、`fixture` 赋值。

```bash
rg --files --hidden --no-ignore .agents-debug/sessions -g windows-x64.cmake
rg --files --hidden --no-ignore .agents-debug/sessions -g native-runtime.json | rg '/resources/windows-amd64/bin/'
rg --files --no-ignore app/build -g 'texture+alpha.osgb'
```

`work` 是 `windows-x64.cmake` 所在目录，其中还有 `entry.cmake`、`llvm-mingw-*`、`clang64/` 及 Wine `.app`。工具链是可复用的缓存。首次准备时运行以下命令。脚本会校验下载包的固定摘要。

```bash
work=.agents-debug/sessions/windows-x64-local/winbuild
python3 app/scripts/fetch_windows_toolchain.py --work "$work"
```

原生构建会复用 `app/build/*/_deps` 下的 PROJ、Draco 和 Basis 源码。如果当前机器还没有这份缓存，可先运行 [macOS 原生构建步骤](platform-updates.md)。独立安装的 NSIS 可直接传入本机 `makensis` 的绝对路径，保留同一安装下的 `share/nsis`。

## Windows 运行时和样本

优先复用上一次完整安装器的运行时。`base` 目录应直接包含 `bin/native-runtime.json`、OSG 插件、DLL、FFmpeg 和 `licenses/`。运行时输入放在 `work/package/` 之外，打包脚本会重建该暂存区。

只有上版安装器时，设置 `previous_installer` 为该文件的路径。用 `7zz` 把所需目录取到独立位置。Homebrew 包名为 `sevenzip`。

```bash
base="$work/runtime-base"
mkdir -p "$base"
7zz x -y -o"$base" "$previous_installer" 'bin/*' 'licenses/*'
test -f "$base/bin/native-runtime.json"
```

选择任意一个上面列出的 `texture+alpha.osgb` 作为 `fixture`，也可使用自有的、无需外部纹理和子瓦片的 OSGB 文件。Wine 验证会把这一个文件复制到临时安装目录，实际生成 `tileset.json` 和 GLB。
