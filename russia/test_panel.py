"""Smoke test for the packaged panel in Chromium with a simulated MSFS host."""
from pathlib import Path
from tempfile import TemporaryDirectory
from zipfile import ZipFile
from xml.etree import ElementTree
import json
import shutil
import threading
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from functools import partial
from playwright.sync_api import sync_playwright


def verify_files(root):
    folder = root / 'Community/m86-satellite'
    for entry in json.loads((folder/'layout.json').read_text())['content']:
        assert (folder/entry['path']).stat().st_size == entry['size']
    plans = list((root/'Routes').glob('*.pln'))
    assert len(plans) == 6
    for route in plans:
        assert len(ElementTree.parse(route).findall('.//ATCWaypoint')) >= 5


def test_archive():
    archive = Path(__file__).resolve().parents[1] / 'dist/M86-Russia-1.19.zip'
    with TemporaryDirectory() as tmp, sync_playwright() as pl:
        with ZipFile(archive) as z:
            z.extractall(tmp)
        verify_files(Path(tmp))
        http = ThreadingHTTPServer(('127.0.0.1', 0), partial(SimpleHTTPRequestHandler, directory=tmp))
        threading.Thread(target=http.serve_forever, daemon=True).start()
        base = f'http://127.0.0.1:{http.server_port}'
        browser = pl.chromium.launch(executable_path=shutil.which('chromium'))
        try:
            page = browser.new_page()
            page.set_default_timeout(5000)
            errors = []
            page.on('pageerror', lambda e: errors.append(e))
            page.goto(base+'/START.html')
            assert page.locator('#fleet article').count() == 39
            page.select_option('#filter', 'all')
            assert page.locator('#fleet article').count() == 50
            page.select_option('#filter', 'ZIP')
            assert page.locator('#fleet article').count() == 6
            page.fill('#q', 'tbm')
            assert page.locator('#fleet article').count() == 1
            page.add_init_script("""
                window.TemplateElement = class extends HTMLElement {
                    connectedCallback() {}
                    disconnectedCallback() {}
                };
                window.checkAutoload = () => {};
                window.latitude = 55.74;
                window.SimVar = {GetSimVarValue(name) {
                    return {'PLANE LATITUDE': latitude, 'PLANE LONGITUDE': 37.53,
                            'PLANE HEADING DEGREES TRUE': 90}[name];
                }};
            """)
            page.route('https://**', lambda r: r.fulfill(
                content_type='image/svg+xml', body='<svg xmlns="http://www.w3.org/2000/svg" width="256" height="256"/>'))
            page.route(base+'/JS/**', lambda r: r.fulfill(content_type='application/javascript', body=''))
            page.route(base+'/Pages/**', lambda r: r.fulfill(content_type='application/javascript', body=''))
            page.route(base+'/SCSS/**', lambda r: r.fulfill(content_type='text/css', body=''))
            page.goto(base+'/Community/m86-satellite/html_ui/InGamePanels/WidgetForVFRMap/WidgetForVFRMap.html')
            page.add_style_tag(content='html,body,widget-vfrmap{display:block;width:600px;height:400px}')
            panel = page.locator('ingame-ui')
            assert page.locator('#tiles img').count() == 0
            panel.dispatch_event('panelActive')
            page.wait_for_selector('#tiles img')
            before = page.locator('#tiles img').first.get_attribute('src')
            assert '55.7400' in page.inner_text('#info')
            assert '90deg' in page.locator('#plane').get_attribute('style')
            page.evaluate('latitude=59.94')
            page.wait_for_function("document.getElementById('info').textContent.includes('59.9400')")
            assert before != page.locator('#tiles img').first.get_attribute('src')
            page.click('#plus')
            assert 'Z14' in page.inner_text('#info')
            page.evaluate('latitude=NaN')
            page.wait_for_function("document.querySelectorAll('#tiles img').length===0")
            assert 'Нет координат' in page.inner_text('#info')
            page.evaluate('latitude=55')
            page.wait_for_selector('#tiles img')
            panel.dispatch_event('panelInactive')
            assert page.locator('#tiles img').count() == 0
            assert not errors, errors
        finally:
            browser.close()
            http.shutdown()
            http.server_close()


if __name__ == '__main__':
    test_archive()
