"""Generate the panel layout, simulator routes and portable Windows archive."""
from pathlib import Path
import json
import os
import subprocess
import tempfile
import zipfile
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parent
os.chdir(ROOT)
panel = Path('Community/m86-satellite')
ui = panel / 'html_ui/InGamePanels/WidgetForVFRMap/WidgetForVFRMap.html'
routes = [
    ('Moscow', 'Москва', 3500, [
        ('UUEE',55.9726,37.4146,622), ('Ostankino',55.8197,37.6117),
        ('Komsomolskaya',55.775,37.655), ('Kremlin',55.752,37.617),
        ('Belorussky',55.776,37.58), ('MoscowCity',55.749,37.538),
        ('Mosfilm',55.724,37.523), ('Vorobyovy',55.709,37.543), ('UUDD',55.409,37.906,588)]),
    ('Petersburg', 'Петербург', 2500, [
        ('ULLI',59.8003,30.2625,78), ('Hermitage',59.94,30.314), ('Lakhta',59.987,30.177),
        ('Kotlin',60.00,29.74), ('Peterhof',59.885,29.909), ('ULLI',59.8003,30.2625,78)]),
    ('Kazan', 'Казань', 2500, [
        ('UWKD',55.606,49.279,411), ('Kaban',55.777,49.12), ('Kremlin',55.8,49.105),
        ('Volga',55.795,48.989), ('UWKD',55.606,49.279,411)]),
    ('Sochi', 'Сочи', 3000, [
        ('URSS',43.45,39.957,89), ('OlympicPark',43.405,39.956), ('Adler',43.421,39.918),
        ('SochiPort',43.58,39.718), ('BlackSea',43.535,39.701), ('URSS',43.45,39.957,89)]),
    ('Baikal', 'Байкал', 6500, [
        ('UIII',52.268,104.389,1675), ('Angara',52.219,104.442), ('Listvyanka',51.858,104.86),
        ('PortBaikal',51.872,104.797), ('UIII',52.268,104.389,1675)]),
    ('Vladivostok', 'Владивосток', 3500, [
        ('UHWW',43.399,132.148,46), ('GoldenHorn',43.11,131.895), ('RusskyBridge',43.065,131.908),
        ('AmurBay',43.171,131.849), ('UHWW',43.399,132.148,46)])
]

def position(point):
    def dms(angle, axis):
        degree, remainder = divmod(round(abs(angle)*360000),360000)
        minute, sec = divmod(remainder,6000)
        return f"""{axis[int(angle<0)]}{degree}° {minute:02d}' {sec/100:05.2f}" """
    alt = point[3] if len(point)==4 else 0
    return dms(point[1],'NS').strip()+','+dms(point[2],'EW').strip()+f',{alt:+010.2f}'

def route(name, alt, points):
    doc=ET.Element('SimBase.Document',Type='AceXML',version='1,0')
    def put(parent,key,value):
        ET.SubElement(parent,key).text=str(value)
    put(doc,'Descr','AceXML Document')
    fp=ET.SubElement(doc,'FlightPlan.FlightPlan')
    a,b=points[0],points[-1]
    for key,value in [('Title','M86 '+name),('FPType','VFR'),('RouteType','Direct'),
                      ('CruisingAlt',alt),('DepartureID',a[0]),('DepartureLLA',position(a)),
                      ('DestinationID',b[0]),('DestinationLLA',position(b)),
                      ('Descr','M86 '+name),('DepartureName',a[0]),('DestinationName',b[0])]:
        put(fp,key,value)
    version=ET.SubElement(fp,'AppVersion')
    put(version,'AppVersionMajor',11)
    put(version,'AppVersionBuild',282174)
    for pt in points:
        wp=ET.SubElement(fp,'ATCWaypoint',id=pt[0])
        put(wp,'ATCWaypointType','Airport' if len(pt)==4 else 'User')
        put(wp,'WorldPosition',position(pt))
        if len(pt)==4:
            put(ET.SubElement(wp,'ICAO'),'ICAOIdent',pt[0])
    ET.indent(doc)
    return ET.tostring(doc,encoding='utf-8',xml_declaration=True)

def build():
    layout=[dict(path=f.relative_to(panel).as_posix(),size=f.stat().st_size,
                 date=116444736000000000+f.stat().st_mtime_ns//100)
            for f in sorted(panel.rglob('*')) if f.is_file() and f.name not in ('manifest.json','layout.json')]
    (panel/'layout.json').write_text(json.dumps({'content':layout},indent=2)+'\n',encoding='utf-8')
    data=json.loads(Path('catalog.json').read_text(encoding='utf-8'))
    assert len({r[0] for r in data['aircraft']})==50
    html=Path('START.template.html').read_text(encoding='utf-8')
    section=ui.read_text(encoding='utf-8').split('<div id="WidgetVFRMapWrap">')[1].split('<section')[0]
    html=html.replace('{{MAP}}','<div id="WidgetVFRMapWrap">'+section)
    html=html.replace('{{DATA}}',json.dumps(data,ensure_ascii=False).replace('</','<\\/'))
    html=html.replace('{{ROUTES}}',''.join(f'<a href="Routes/{name}.pln" download>{label}</a>' for name,label,*_ in routes))
    out=Path('../dist/M86-Russia-1.19.zip')
    out.parent.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        exe=Path(tmp)/'M86-Mods.exe'
        subprocess.run(['go','build','-buildvcs=false','-trimpath','-ldflags=-s -w','-o',str(exe),'./loader'],
                       env=dict(os.environ,GOOS='windows',GOARCH='amd64',CGO_ENABLED='0'),check=True)
        with zipfile.ZipFile(out,'w',zipfile.ZIP_DEFLATED) as z:
            for f in sorted(panel.rglob('*')):
                if f.is_file():
                    z.write(f)
            z.write(exe,exe.name)
            z.write('README.md')
            z.write('M86-1070-SDR.ini')
            z.writestr('START.html',html)
            for name,_,alt,points in routes:
                z.writestr(f'Routes/{name}.pln',route(name,alt,points))
    print(out.resolve())

if __name__=='__main__':
    build()
