"""Build a dependency-free VSIX from the local extension sources."""
from pathlib import Path
from zipfile import ZipFile, ZIP_DEFLATED
import json
import sys

root = Path(__file__).resolve().parent
meta = json.loads((root/'package.json').read_text())
if len(sys.argv) > 2:
    meta['version'] = sys.argv[2]
files = ['package.json','grammar.json','language.json','extension.js','snippets.json','README.md','gofa.svg']
root_license = root.parent.parent / 'LICENSE'
manifest = f'''<?xml version="1.0" encoding="utf-8"?>
<PackageManifest Version="2.0.0" xmlns="http://schemas.microsoft.com/developer/vsx-schema/2011">
<Metadata>
<Identity Language="en-US" Id="{meta['name']}" Version="{meta['version']}" Publisher="{meta['publisher']}"/>
<DisplayName>{meta['displayName']}</DisplayName>
<Description xml:space="preserve">{meta['description']}</Description>
<License>extension/LICENSE</License>
<Categories>Programming Languages,Formatters</Categories>
<Properties>
<Property Id="Microsoft.VisualStudio.Code.Engine" Value="{meta['engines']['vscode']}"/>
<Property Id="Microsoft.VisualStudio.Code.ExtensionKind" Value="workspace"/>
</Properties>
</Metadata>
<Installation><InstallationTarget Id="Microsoft.VisualStudio.Code"/></Installation>
<Dependencies/>
<Assets><Asset Type="Microsoft.VisualStudio.Code.Manifest" Path="extension/package.json" Addressable="true"/></Assets>
</PackageManifest>'''
content = '''<?xml version="1.0" encoding="utf-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="json" ContentType="application/json"/>
<Default Extension="svg" ContentType="image/svg+xml"/>
<Default Extension="js" ContentType="application/javascript"/>
<Default Extension="md" ContentType="text/markdown"/>
<Default Extension="vsixmanifest" ContentType="text/xml"/>
</Types>'''
dest = sys.argv[1] if len(sys.argv)>1 else f"{meta['name']}-{meta['version']}.vsix"
with ZipFile(dest, 'x', ZIP_DEFLATED) as z:
    z.writestr('extension.vsixmanifest', manifest)
    z.writestr('[Content_Types].xml', content)
    for f in files:
        if f == 'package.json':
            z.writestr('extension/package.json', json.dumps(meta,ensure_ascii=False))
        else:
            z.write(root/f, 'extension/'+f)
    if root_license.is_file():
        z.write(root_license, 'extension/LICENSE')
