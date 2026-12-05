import argparse
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import struct
import subprocess
import time
from tempfile import TemporaryDirectory
from urllib.request import urlopen

from playwright.sync_api import expect, sync_playwright

repo = Path(__file__).resolve().parents[2]
parser = argparse.ArgumentParser(description="Exercise the native plugin and verify a real MP4 export.")
parser.add_argument("--server", type=Path, required=True, help="Path to the CLIProxyAPI executable")
parser.add_argument("--plugin", type=Path, required=True, help="Path to the compiled video-merge library")
parser.add_argument("--chromium", default="chromium", help="Executable name or path")
args = parser.parse_args()
with TemporaryDirectory(prefix='agw-video-merge-smoke-') as directory:
    root = Path(directory)
    plugins = root / 'plugins'
    plugins.mkdir()
    shutil.copy2(args.plugin, plugins)
    static = root / 'static'
    static.mkdir()
    shutil.copy2(repo / 'dist/index.html', static / 'management.html')
    red = root / 'red-landscape.mp4'
    blue = root / 'blue-portrait.webm'
    broken = root / 'invalid.mp4'
    merged = root / 'merged.mp4'
    broken.write_text('this is not a video')
    subprocess.run(['ffmpeg', '-v', 'error', '-f', 'lavfi', '-i', 'color=red:s=160x90:r=25:d=1',
        '-f', 'lavfi', '-i', 'sine=frequency=440:sample_rate=44100:duration=0.6',
        '-c:v', 'libx264', '-c:a', 'aac', str(red)], check=True)
    subprocess.run(['ffmpeg', '-v', 'error', '-f', 'lavfi', '-i', 'color=blue:s=90x160:r=24:d=1',
        '-c:v', 'libvpx-vp9', str(blue)], check=True)
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        port = sock.getsockname()[1]
    base = f'http://127.0.0.1:{port}'
    admin = secrets.token_hex(24)
    cfg = root / 'config.yaml'
    cfg.write_text(f"""config-version: 8
server:
  host: 127.0.0.1
  port: {port}
management:
  secret-key: {admin}
  disable-auto-update-panel: true
oauth:
  auth-dir: {root}/auth
plugins:
  enabled: true
  dir: {plugins}
  configs:
    video-merge:
      enabled: true
""")
    with (root / 'server.log').open('w') as log:
        process = subprocess.Popen([str(args.server.resolve()), '-local-model', '-config', str(cfg)],
            cwd=root, env=dict(os.environ, MANAGEMENT_STATIC_PATH=str(static)), stdout=log, stderr=log)
        try:
            for _ in range(80):
                try:
                    with urlopen(base + '/healthz', timeout=1) as response:
                        assert response.status == 200
                    break
                except OSError:
                    if process.poll() is not None:
                        raise
                    time.sleep(0.15)
            else:
                raise RuntimeError('Temporary backend did not start')
            plugin_index = '/v0/resource/plugins/video-merge/index.html'
            with urlopen(base + plugin_index, timeout=5) as response:
                assert '<title>Ghép video</title>' in response.read().decode()

            with sync_playwright() as playwright:
                executable = shutil.which(args.chromium)
                if not executable:
                    parser.error("Chromium executable not found")
                browser = playwright.chromium.launch(executable_path=executable)
                page = browser.new_page(locale='vi-VN', reduced_motion='reduce', viewport={'width': 1440, 'height': 1100})
                page.set_default_timeout(10000)
                page.route('**/*', lambda route: route.continue_() if route.request.url.startswith(base) else route.abort())
                page.on('pageerror', lambda error: print('Page error', error))
                page.on('console', lambda message: print(message.text) if message.type == 'error' else None)
                page.goto(base + '/management.html#/tasks')
                page.get_by_placeholder('Nhập key quản lý').fill(admin)
                page.get_by_role('button', name='Đăng nhập', exact=True).click()
                expect(page.get_by_placeholder('Nhập key quản lý')).not_to_be_visible()
                page.evaluate("location.hash = '#/tasks'")
                page.get_by_role('main').get_by_role('link', name='Ghép video', exact=True).click()
                panel = page.frame_locator('iframe[title="Ghép video"]')
                expect(panel.get_by_role('heading', name='Ghép video')).to_be_visible()
                panel.get_by_label('Thêm clip', exact=True).set_input_files([str(red), str(blue)])
                panel.get_by_role('button', name='Đưa clip 2 lên').click()
                expect(panel.get_by_role('listitem').first).to_contain_text('blue-portrait.webm')
                panel.get_by_role('button', name='Ghép video', exact=True).click()
                download = panel.get_by_role('link', name='Tải video MP4')
                expect(download.or_(panel.get_by_role('alert'))).to_be_visible(timeout=45000)
                if not download.is_visible():
                    raise AssertionError(panel.get_by_role('alert').inner_text())
                with page.expect_download() as pending:
                    download.click()
                pending.value.save_as(merged)
                panel.get_by_role('button', name='Bỏ clip 2').click()
                expect(panel.get_by_role('button', name='Ghép video', exact=True)).to_be_disabled()
                panel.get_by_label('Thêm clip', exact=True).set_input_files(str(broken))
                panel.get_by_role('button', name='Ghép video', exact=True).click()
                expect(panel.get_by_role('alert')).to_have_text('Không đọc được clip 2. Hãy kiểm tra tệp video.', timeout=45000)
                browser.close()
            metadata = json.loads(subprocess.check_output(['ffprobe', '-v', 'error', '-show_streams',
                                                          '-show_format', '-of', 'json', str(merged)]))
            video, audio = metadata['streams']
            assert (video['width'], video['height'], video['codec_name'], audio['codec_name']) == (90, 160, 'h264', 'aac')
            assert 1.9 <= float(metadata['format']['duration']) <= 2.15
            def center_color(seconds):
                return tuple(subprocess.check_output(['ffmpeg', '-v', 'error', '-ss', seconds, '-i',
                    str(merged), '-frames:v', '1', '-vf', 'crop=2:2:44:80', '-f', 'rawvideo', '-pix_fmt', 'rgb24', '-'])[:3])
            first, second = center_color('0.25'), center_color('1.25')
            assert first[2] > 180 and first[0] < 60, first
            assert second[0] > 180 and second[2] < 60, second
            def peak_audio(seconds):
                pcm = subprocess.check_output(['ffmpeg', '-v', 'error', '-ss', seconds, '-i',
                    str(merged), '-t', '0.15', '-vn', '-ac', '1', '-ar', '8000',
                    '-f', 's16le', '-'])
                return max(abs(sample) for sample, in struct.iter_unpack('<h', pcm))
            assert peak_audio('0.25') < 20, 'The silent clip acquired sound'
            assert peak_audio('1.25') > 500, "The second clip lost its audio"
            print('PASS: native plugin registration, warehouse shortcut, reordered mixed-format export, silent + audio clips, corrupt input error')
        except Exception:
            print((root / 'server.log').read_text().splitlines()[-15:])
            raise
        finally:
            process.terminate()
            try:
                process.wait(timeout=6)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()
