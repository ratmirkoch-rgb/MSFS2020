// North-up Web Mercator. Request only tiles intersecting the visible panel.
function satellite(root, position) {
    const find = id => root.querySelector('#' + id);
    const layer = find('tiles');
    let zoom = 13, active = false, timer = null;
    const tiles = new Map();

    function warn(message) {
        find('warning').textContent = message;
        find('warning').style.display = message ? 'block' : 'none';
    }
    function clear() {
        layer.innerHTML = '';
        tiles.clear();
        warn('');
    }
    function refresh() {
        if (!active) return;
        const w = layer.clientWidth, h = layer.clientHeight;
        if (!w || !h) return;
        let p;
        try { p = position(); } catch (_) { p = null; }
        if (!p || !Number.isFinite(p.lat) || !Number.isFinite(p.lon) ||
            Math.abs(p.lon) > 180 || Math.abs(p.lat) > 85.05112878) {
            clear();
            find('plane').style.display = 'none';
            find('info').textContent = 'M86 · Нет координат MSFS или вне покрытия';
            return;
        }
        const n = Math.pow(2, zoom), a = p.lat * Math.PI / 180;
        const x = Math.round((p.lon + 180) / 360 * n * 256 - w / 2);
        const y = Math.round((1 - Math.log(Math.tan(Math.PI / 4 + a / 2)) / Math.PI) * n * 128 - h / 2);
        const visible = new Set();
        for (let i = Math.floor(x / 256); i * 256 < x + w; i++) {
            for (let j = Math.max(0, Math.floor(y / 256)); j < n && j * 256 < y + h; j++) {
                const key = zoom + '/' + j + '/' + ((i + n) % n);
                visible.add(key);
                let img = tiles.get(key);
                if (!img) {
                    img = document.createElement('img');
                    img.alt = '';
                    tiles.set(key, img);
                    img.onerror = () => {
                        if (tiles.get(key) === img) {
                            img.failed = true;
                            warn('Нет снимков · Проверь интернет или нажми ↻');
                        }
                    };
                    img.src = 'https://server.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/' + key;
                    layer.appendChild(img);
                }
                img.style.left = (i * 256 - x) + 'px';
                img.style.top = (j * 256 - y) + 'px';
            }
        }
        let failed = false;
        tiles.forEach((img, key) => {
            if (!visible.has(key)) {
                layer.removeChild(img);
                tiles.delete(key);
            } else if (img.failed) failed = true;
        });
        if (!failed) warn('');
        find('plane').style.display = 'block';
        find('plane').style.transform = 'rotate(' + (Number.isFinite(p.heading) ? p.heading : 0) + 'deg)';
        find('info').textContent = (p.label || 'M86') + '  ·  ' + p.lat.toFixed(4) + '  ' +
            p.lon.toFixed(4) + '  ·  Z' + zoom + '  ·  N ↑';
    }
    find('plus').onclick = () => { zoom = Math.min(17, zoom + 1); refresh(); };
    find('minus').onclick = () => { zoom = Math.max(6, zoom - 1); refresh(); };
    find('retry').onclick = () => { clear(); refresh(); };
    return function setActive(value) {
        active = value;
        clearInterval(timer);
        if (!active) { clear(); return; }
        refresh();
        timer = setInterval(refresh, 500);
    };
}
if (typeof TemplateElement !== 'undefined') {
    class M86Widget extends TemplateElement {
        connectedCallback() {
            super.connectedCallback();
            // Coherent can attach this element before parsing the panel children.
            this.initMap = () => this.bindMap();
            if (document.readyState === 'loading') {
                document.addEventListener('DOMContentLoaded', this.initMap);
            } else this.bindMap();
        }
        bindMap() {
            const ui = this.querySelector('ingame-ui');
            const activate = satellite(this, () => ({
                lat: SimVar.GetSimVarValue('PLANE LATITUDE', 'degrees'),
                lon: SimVar.GetSimVarValue('PLANE LONGITUDE', 'degrees'),
                heading: SimVar.GetSimVarValue('PLANE HEADING DEGREES TRUE', 'degrees')
            }));
            const start = () => activate(true);
            const stop = () => activate(false);
            ui.addEventListener('panelActive', start);
            ui.addEventListener('panelInactive', stop);
            // Handle an activation delivered while the document was loading.
            if (!ui.classList.contains('panelInvisible')) start();
            this.stopMap = () => {
                stop();
                ui.removeEventListener('panelActive', start);
                ui.removeEventListener('panelInactive', stop);
            };
        }
        disconnectedCallback() {
            document.removeEventListener('DOMContentLoaded', this.initMap);
            if (this.stopMap) this.stopMap();
            super.disconnectedCallback();
        }
    }
    window.customElements.define('widget-vfrmap', M86Widget);
    checkAutoload();
}
