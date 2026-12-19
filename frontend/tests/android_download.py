"""Check an isolated WackyBooks instance with a fresh database and optional embedded APK."""
import argparse
import hashlib
from pathlib import Path
import secrets

from playwright.sync_api import sync_playwright


def exercise(browser, base, apk):
    context = browser.new_context()
    endpoint = base + '/api/android/apk'
    assert context.request.get(endpoint).status == 401
    password = secrets.token_urlsafe(16)
    assert context.request.get(base + '/api/session').json()['setup'], 'Use an empty test database'
    assert context.request.post(base + '/api/login', data={'password': password}).ok
    session = context.request.get(base + '/api/session').json()
    if apk:
        assert session['androidAPK'] == apk.name
        head = context.request.head(endpoint)
        assert head.ok and int(head.headers['content-length']) == apk.stat().st_size
        assert head.headers['content-type'] == 'application/vnd.android.package-archive'
        assert head.headers['content-disposition'] == f'attachment; filename="{apk.name}"'
        part = context.request.get(endpoint, headers={'Range': 'bytes=0-3'})
        assert part.status == 206 and part.body() == b'PK\x03\x04'
        digest = hashlib.sha256(apk.read_bytes()).digest()
        if apk.name == 'WackyBooks.apk':
            update = session['androidUpdate']
            assert update['code'] > 0 and update['version'] and update['notes']
            assert update['size'] == apk.stat().st_size and update['sha256'] == digest.hex()
    else:
        assert 'androidAPK' not in session and context.request.get(endpoint).status == 404
    for width in (1366, 360):
        page = context.new_page()
        page.set_viewport_size({'width': width, 'height': 840})
        page.goto(base, wait_until='networkidle')
        page.locator('summary[aria-label^="账户菜单"]').click()
        page.get_by_role('button', name='关于', exact=True).click()
        link = page.get_by_role('link', name='下载 Android 客户端')
        link.wait_for()
        page.get_by_text(f"服务端 {session['version']}", exact=True).wait_for()
        assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
        if apk:
            assert ('调试版' in link.inner_text()) == ('-debug' in apk.name)
            with page.expect_download() as result:
                link.click()
            assert result.value.suggested_filename == apk.name
            assert hashlib.sha256(result.value.path().read_bytes()).digest() == digest
        else:
            assert link.get_attribute('href') == 'https://github.com/wolcengit/WackyBooks/releases/latest/download/WackyBooks.apk'
        page.close()
    context.close()
    print('PASS desktop and mobile About page:', apk or 'GitHub fallback')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('base', help='URL of a temporary empty test server')
    parser.add_argument('apk', type=Path, nargs='?', help='Expected installer, omit for server-only builds')
    args = parser.parse_args()
    with sync_playwright() as playwright, playwright.chromium.launch() as browser:
        exercise(browser, args.base.rstrip('/'), args.apk)
