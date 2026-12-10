#!/usr/bin/env python3
"""在 macOS 上用 llvm-mingw 交叉编译 Windows x64 转换器，并用 MyGo 打出安装包。

资源目录（DLL、OSG 插件、FFmpeg、许可文件）沿用上一版整包：--base 指向该包的 resources/windows-amd64。
只替换 bin/osgb-tiles.exe 与主程序，再重写资源清单并核验。安装包由 MyGo 调用本机 makensis 生成。

前置：python3 app/scripts/fetch_windows_toolchain.py --work <目录>；brew install makensis llvm
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

SCRIPT = Path(__file__).resolve()
APP = SCRIPT.parents[1]
ROOT = APP.parent
sys.path.insert(0, str(SCRIPT.parent))
import build  # noqa: E402

PLATFORM = 'windows-amd64'


def run(command, cwd=None, env=None):
    print('+', ' '.join(str(part) for part in command), flush=True)
    subprocess.run([str(part) for part in command], cwd=cwd, env=env, check=True)


def version():
    return json.loads((APP / 'mygo.json').read_text(encoding='utf-8'))['version']


def wine_binary(work):
    found = sorted(work.glob('*.app/Contents/Resources/wine/bin/wine'))
    if not found:
        raise SystemExit(f'缺少 Wine：先运行 fetch_windows_toolchain.py --work {work}')
    return found[0]


def build_native(work):
    llvm_dirs = sorted(path for path in work.glob('llvm-mingw-*') if path.is_dir())
    if not llvm_dirs or not (work / 'clang64').is_dir() or not (work / 'windows-x64.cmake').is_file():
        raise SystemExit(f'工具链不完整：先运行 fetch_windows_toolchain.py --work {work}')
    build_dir = work / 'build'
    sources = sorted((APP / 'build').glob('*/_deps'))
    if not sources:
        raise SystemExit('缺少 PROJ/Draco/Basis 源码缓存：先执行一次 macOS native 构建')
    if not (build_dir / 'build.ninja').is_file():
        run(['cmake', '-S', ROOT / 'native', '-B', build_dir, '-G', 'Ninja',
             '-DCMAKE_BUILD_TYPE=Release', f'-DCMAKE_TOOLCHAIN_FILE={work / "windows-x64.cmake"}',
             f'-DCMAKE_PREFIX_PATH={work / "clang64"}', f'-DCMAKE_PROJECT_TOP_LEVEL_INCLUDES={work / "entry.cmake"}',
             f'-DFETCHCONTENT_SOURCE_DIR_PROJ={sources[0] / "proj-src"}',
             f'-DFETCHCONTENT_SOURCE_DIR_DRACO={sources[0] / "draco-src"}',
             f'-DFETCHCONTENT_SOURCE_DIR_BASIS_UNIVERSAL={sources[0] / "basis_universal-src"}'])
    run(['ninja', '-C', build_dir, 'osgb-tiles'])
    binary = build_dir / 'osgb-tiles.exe'
    if not binary.is_file():
        raise SystemExit(f'交叉编译没有产出 {binary}')
    return binary


def capabilities(work, binary):
    env = dict(os.environ, WINEPREFIX=str(work / 'wineprefix'), WINEDEBUG='-all', WINEDLLOVERRIDES='mscoree,mshtml=')
    output = subprocess.run([str(wine_binary(work)), str(binary), '--capabilities'], env=env, check=True,
                            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=180).stdout
    return json.loads(output)


def stage(work, binary, base, version):
    workspace = work / 'package'
    if workspace.exists():
        shutil.rmtree(workspace)
    shutil.copytree(APP, workspace / 'app',
                    ignore=shutil.ignore_patterns('build', 'dist', 'sdk', '.DS_Store', '__pycache__', 'resources'))
    resources_root = workspace / 'app' / 'resources'
    resources_root.mkdir()
    for shared in (APP / 'resources').iterdir():
        if shared.is_file():  # 图标等 MyGo 打包资源
            shutil.copy2(shared, resources_root / shared.name)
    resources = resources_root / PLATFORM
    shutil.copytree(base, resources)
    previous = json.loads((resources / 'bin' / 'native-runtime.json').read_text(encoding='utf-8'))
    shutil.copy2(binary, resources / 'bin' / 'osgb-tiles.exe')
    env = dict(os.environ, GOOS='windows', GOARCH='amd64', CGO_ENABLED='0')
    # 浏览器入口与桌面包共用同一份 console 构建。
    run(['go', 'build', '-trimpath', '-o', resources / 'osgb-tiles-browser.exe', './cmd/osgb-tiles-app'], cwd=workspace / 'app', env=env)
    (resources / 'Start Browser.cmd').write_text(
        '@echo off\ncd /d "%~dp0"\n"%~dp0osgb-tiles-browser.exe" --browser\nif errorlevel 1 pause\n',
        encoding='ascii', newline='\r\n')
    (resources / 'README-Windows.txt').write_text(
        'Windows x64 完整包：请先解压整个目录，保留 bin、插件、DLL 和 licenses。\n'
        '便携桌面包：双击 OSGB 转 3D Tiles.exe，打开桌面界面并自动启用内置 HTTPS 服务（0.0.0.0:42225）。\n'
        '可选个人安装：运行 osgb-tiles-setup-*.exe，默认安装到当前用户的 LocalAppData\\Programs，无需管理员权限。\n'
        '没有 WebView2 或不想安装：运行 Start Browser.cmd；在浏览器手动填写本机路径，按终端 Ctrl+C 停止。\n'
        '若需要桌面窗口，可从微软下载 WebView2 安装器，以普通用户身份运行：\n'
        'https://go.microsoft.com/fwlink/p/?LinkId=2124703\n', encoding='utf-8-sig')
    found = capabilities(work, resources / 'bin' / 'osgb-tiles.exe')
    if found.get('version') != version:
        raise SystemExit(f'native 版本 {found.get("version")} 与 mygo.json 的 {version} 不一致')
    build.write_runtime_manifest(resources, PLATFORM, previous['plugins'], previous['pluginDirectories'], found)
    build.verify_resources(resources, expected_platform=PLATFORM)
    readobj = shutil.which('llvm-readobj') or '/opt/homebrew/opt/llvm/bin/llvm-readobj'
    if Path(readobj).is_file():
        run([sys.executable, APP / 'tests' / 'verify_windows_imports.py', resources / 'bin', '--llvm-readobj', readobj])
    print(f'资源已就绪：{resources}（native {version}）', flush=True)
    return workspace / 'app'


def find_makensis(explicit):
    candidates = [explicit] if explicit else []
    candidates += [shutil.which('makensis'), '/opt/homebrew/opt/makensis/bin/makensis']
    for candidate in candidates:
        if candidate and Path(candidate).is_file():
            return Path(candidate).resolve()
    raise SystemExit('缺少 makensis：brew install makensis，或用 --makensis 指定')


def package(work, app_dir, makensis):
    # 复制或独立的 makensis 依赖 NSISDIR 指向自己的 share/nsis。
    share = makensis.parents[1] / 'share' / 'nsis'
    if not (share / 'Include').is_dir():
        raise SystemExit(f'{makensis} 缺少 NSIS 资源目录 {share}')
    # MyGo 通过 PATH 探测 makensis，NSISDIR 让复制或独立安装的 NSIS 找到自己的资源。
    env = dict(os.environ, NSISDIR=str(share), PATH=str(makensis.parent) + os.pathsep + os.environ.get('PATH', ''))
    run(['go', 'tool', 'mygo', 'build', '--platform', 'windows/amd64'], cwd=app_dir, env=env)
    installers = sorted((app_dir / 'dist' / PLATFORM).glob('osgb-tiles-setup-*-amd64.exe'))
    if not installers:
        raise SystemExit('MyGo 没有生成安装包')
    return installers[-1]


def deliver(installer, version, target_dir=None):
    target_dir = target_dir or APP / 'dist' / f'v{version}'
    target_dir.mkdir(parents=True, exist_ok=True)
    copy = target_dir / installer.name
    shutil.copy2(installer, copy)
    sums = target_dir / 'SHA256SUMS'
    entries = {}
    if sums.is_file():
        for line in sums.read_text(encoding='utf-8').splitlines():
            value, _, name = line.partition('  ')
            if name:
                entries[name] = value
    entries[copy.name] = build.sha(copy)  # 与同一版本的 DMG 等产物并列，不覆盖其它条目
    sums.write_text(''.join(f'{value}  {name}\n' for name, value in sorted(entries.items())), encoding='utf-8')
    print(f'安装包：{copy}\nSHA-256：{build.sha(copy)}', flush=True)
    return copy


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--work', type=Path, required=True, help='工具链工作目录，与 fetch_windows_toolchain.py 相同')
    parser.add_argument('--base', type=Path, help='上一版 resources/windows-amd64 目录，提供 DLL、插件、FFmpeg 和许可文件')
    parser.add_argument('--skip-native', action='store_true', help='复用已有的 <work>/build/osgb-tiles.exe')
    parser.add_argument('--skip-package', action='store_true', help='只准备资源目录，不生成安装包')
    parser.add_argument('--makensis', type=Path, help='makensis 路径；默认用 PATH 或 Homebrew 安装')
    parser.add_argument('--dist', type=Path, help='产物目录；默认 app/dist/v<版本>')
    args = parser.parse_args()
    work = args.work.resolve()
    current = version()
    binary = work / 'build' / 'osgb-tiles.exe'
    if not args.skip_native:
        binary = build_native(work)
    elif not binary.is_file():
        raise SystemExit(f'缺少 {binary}：去掉 --skip-native 重新编译')
    if not args.base:
        parser.error('需要 --base 指向上一版 Windows 资源目录')
    base = args.base.resolve()
    if not (base / 'bin' / 'native-runtime.json').is_file():
        raise SystemExit(f'{base} 不是打包后的 Windows 资源目录')
    app_dir = stage(work, binary, base, current)
    if args.skip_package:
        return 0
    installer = package(work, app_dir, find_makensis(args.makensis))
    deliver(installer, current, args.dist)
    return 0


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (subprocess.CalledProcessError, RuntimeError) as error:
        sys.exit(str(error))
