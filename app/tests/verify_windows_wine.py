#!/usr/bin/env python3
"""在 Wine 中静默安装 Windows 安装包并做冒烟验证。

验证内容：安装后的三个程序为 AMD64、资源清单哈希和版本正确、转换器可用、真实 OSGB 转换成功、事件流按序号完整送达并给出终态。
Wine 不提供 WebView2，因此这里的桌面窗口不在验证范围内；命令行和浏览器模式的服务端与真机一致。
"""
import argparse
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import time
import urllib.request

APP = Path(__file__).resolve().parents[1]
ROOT = APP.parent
sys.path.insert(0, str(APP / 'scripts'))


def configure():
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, 'reconfigure'):
            stream.reconfigure(encoding='utf-8', errors='replace')


def wine_from(root):
    found = sorted(Path(root).glob('**/*.app/Contents/Resources/wine/bin/wine'))
    if not found:
        raise SystemExit(f'在 {root} 下找不到 Wine 可执行文件，用 --wine 指定')
    return found[0]


def installed_directory(prefix, name):
    matches = list(Path(prefix).glob(f'drive_c/users/*/AppData/Local/Programs/{name}'))
    if not matches:
        raise SystemExit(f'安装后找不到程序目录：{prefix}')
    return matches[0]


def verify_amd64(executable):
    with executable.open('rb') as stream:
        dos_signature = stream.read(2)
        stream.seek(0x3c)
        pe_offset = int.from_bytes(stream.read(4), 'little')
        stream.seek(pe_offset)
        header = stream.read(26)  # signature, COFF header, optional header magic
    if dos_signature != b'MZ' or len(header) < 26 or header[:4] != b'PE\0\0':
        raise SystemExit(f'{executable.name} 缺少有效的 PE 文件头')
    machine = int.from_bytes(header[4:6], 'little')
    magic = int.from_bytes(header[24:26], 'little')
    if machine != 0x8664 or magic != 0x20b:
        raise SystemExit(f'{executable.name} 需要 Windows x64，实际 Machine={machine:#06x}, Magic={magic:#05x}')


def windows_path(folder, prefix):
    relative = Path(folder).relative_to(Path(prefix) / 'drive_c')
    return 'C:\\' + str(relative).replace('/', '\\')


def verify(installer, wine, prefix, fixture, keep):
    import build  # 复用资源清单核验
    env = dict(os.environ, WINEPREFIX=str(prefix), WINEDEBUG='-all', WINEDLLOVERRIDES='mscoree,mshtml=')
    subprocess.run([str(wine), str(installer), '/S'], env=env, check=True, timeout=600)
    program = installed_directory(prefix, 'OSGB 转 3D Tiles')
    print(f'已安装：{program.relative_to(prefix)}', flush=True)
    for name in ['OSGB 转 3D Tiles.exe', 'osgb-tiles-browser.exe', 'Start Browser.cmd', 'README-Windows.txt']:
        if not (program / name).is_file():
            raise SystemExit(f'缺少安装文件：{name}')
    browser = program / 'osgb-tiles-browser.exe'
    for executable in (program / 'OSGB 转 3D Tiles.exe', browser, program / 'bin/osgb-tiles.exe'):
        verify_amd64(executable)
    print('桌面程序、浏览器入口和转换器均为 PE32+ AMD64', flush=True)
    build.verify_resources(program, expected_platform='windows-amd64')
    print('资源清单哈希核验通过', flush=True)
    config = json.loads((APP / 'mygo.json').read_text(encoding='utf-8'))
    expected = config['version']
    version = subprocess.check_output([str(wine), str(browser), '--version'], env=env, timeout=120).decode().strip()
    print(version, flush=True)
    if version != f'osgb-tiles-app {expected} (windows/amd64)':
        raise SystemExit(f'版本不符：{version}')
    doctor = subprocess.check_output([str(wine), str(browser), '--doctor'], env=env, timeout=300).decode('utf-8', 'replace')
    if '可用：true' not in doctor:
        raise SystemExit('转换器不可用：' + doctor[-800:])
    print('转换器可用', flush=True)
    if not fixture:
        print('未提供 --fixture，跳过转换验证', flush=True)
        return
    full = program / 'wine-smoke'
    shutil.rmtree(full, ignore_errors=True)
    full.mkdir()
    shutil.copy2(fixture, full / 'fixture.osgb')
    base = windows_path(full, prefix)
    log_path = full / 'service.log'
    with log_path.open('w', encoding='utf-8') as log:
        service = subprocess.Popen([str(wine), str(browser), '--headless', '--addr', '127.0.0.1:0', '--https-addr', 'off',
                                    '--data-dir', base + '\\state'], env=env, stdout=log, stderr=subprocess.STDOUT)
        try:
            url = None
            for _ in range(480):
                match = re.search(r'http://127\.0\.0\.1:\d+/', log_path.read_text(encoding='utf-8', errors='replace'))
                if match:
                    url = match.group(0).rstrip('/')
                    break
                if service.poll() is not None:
                    raise SystemExit('服务提前退出：' + log_path.read_text(encoding='utf-8', errors='replace')[-1500:])
                time.sleep(.25)
            if not url:
                raise SystemExit('没有取得本机地址')

            def request(path, body=None):
                raw = None if body is None else json.dumps(body).encode()
                with urllib.request.urlopen(urllib.request.Request(url + path, data=raw, headers={'Content-Type': 'application/json'}),
                                            timeout=30) as response:
                    return json.load(response)

            config_api = request('/api/config')
            if config_api['version'] != expected or not config_api['sidecar']['available']:
                raise SystemExit(f'配置接口异常：{config_api}')
            job = request('/api/conversions/jobs', {'input': base + '\\fixture.osgb', 'output': base + '\\tiles',
                                                    'srs': 'ENU:31.2,121.4,10'})
            for _ in range(1200):
                state = request('/api/jobs/' + job['id'])
                if state['state'] in {'succeeded', 'failed', 'canceled'}:
                    break
                time.sleep(.25)
            if state['state'] != 'succeeded':
                raise SystemExit(f'转换失败：{state}')
            tiles = full / 'tiles'
            if not (tiles / 'tileset.json').is_file() or not list(tiles.rglob('*.glb')):
                raise SystemExit('转换没有产出 tileset.json 或 GLB')
            print(f'转换成功：{len(list(tiles.rglob("*.glb")))} 个 GLB', flush=True)
            with urllib.request.urlopen(url + '/api/jobs/' + job['id'] + '/events?after=0', timeout=60) as response:
                body = response.read().decode()
            kind, sequences, terminal = None, [], False
            for line in body.splitlines():
                if line.startswith('event: '):
                    kind = line[7:].strip()
                elif line.startswith('data: '):
                    payload = json.loads(line[6:])
                    if kind == 'log' and payload.get('line'):
                        sequences.append(payload['line']['seq'])
                    elif kind == 'state' and payload.get('job', {}).get('state') in {'succeeded', 'failed', 'canceled'}:
                        terminal = True
            if sequences != list(range(1, len(sequences) + 1)) or not sequences or sequences[-1] != state['sequence']:
                raise SystemExit(f'事件流漏行：末尾 {sequences[-3:]}，任务序号 {state["sequence"]}')
            if not terminal:
                raise SystemExit('事件流没有送达终态')
            print(f'事件流完整：{len(sequences)} 行日志与终态', flush=True)
        finally:
            service.terminate()
            try:
                service.wait(timeout=10)
            except subprocess.TimeoutExpired:
                service.kill()
    if not keep:
        shutil.rmtree(full, ignore_errors=True)


def main():
    configure()
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--installer', type=Path, required=True)
    parser.add_argument('--wine', type=Path, help='Wine 可执行文件；默认在 --wine-root 下查找')
    parser.add_argument('--wine-root', type=Path, default=None, help='包含 Wine .app 的目录，例如工具链工作目录')
    parser.add_argument('--prefix', type=Path, default=None, help='WINEPREFIX；默认与安装包同目录的 wineprefix')
    parser.add_argument('--fixture', type=Path, help='用于转换验证的 OSGB；默认取 app/build 下最新的 texture+alpha.osgb')
    parser.add_argument('--keep', action='store_true', help='保留转换产物，便于排查')
    args = parser.parse_args()
    installer = args.installer.resolve()
    wine = args.wine or wine_from(args.wine_root or installer.parent)
    prefix = (args.prefix or installer.parent / 'wineprefix').resolve()
    prefix.mkdir(parents=True, exist_ok=True)
    fixture = args.fixture
    if not fixture:
        candidates = sorted((APP / 'build').glob('*/test-data-*/texture+alpha.osgb'))
        fixture = candidates[0] if candidates else None
    verify(installer, Path(wine), prefix, fixture, args.keep)
    print('Wine 验证通过', flush=True)
    return 0


if __name__ == '__main__':
    sys.exit(main())
