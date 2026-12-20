"""Exercise bundled offline assets with a simulated Android message channel."""
import json
import io
import time
import zipfile
import struct
import tarfile
import zlib
from pathlib import Path
from playwright.sync_api import sync_playwright

ROOT = Path(__file__).resolve().parents[2]
ASSETS = ROOT / 'android/app/src/main/assets'
BUNDLES = ROOT / 'internal/webui/dist'
reader = 'a' * 32
files = {'md': '# Demo heading\n\nSome **text** and some **text**.\n\n'+'Literal [match]. '*101, 'csv': 'A,B\n1,2', 'txt': ['Part one', 'Part two'],
         'chm': [json.dumps('<p>chapter one</p>'), json.dumps('<p>chapter two</p>'+''.join(f'<p data-anchor="paragraph-{n}">Offline paragraph {n:03d} '+('wrap the same words '*7)+'</p>' for n in range(90)))], 'mp3': ''}
document=io.BytesIO()
with zipfile.ZipFile(document,'w') as archive:
    archive.writestr('word/document.xml','<w:document xmlns:w="urn:w"><w:p><w:r><w:t>Offline document</w:t></w:r></w:p></w:document>')
files['docx']=document.getvalue()
files['webm']=(ROOT/'android/app/src/androidTest/assets/resume.webm').read_bytes()
epub=io.BytesIO()
with zipfile.ZipFile(epub,'w') as archive:
    archive.writestr('mimetype','application/epub+zip')
    archive.writestr('META-INF/container.xml','<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="EPUB/book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>')
    archive.writestr('EPUB/book.opf','<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="id">wb-directory</dc:identifier><dc:title>Directory</dc:title><dc:language>en</dc:language></metadata><manifest><item id="nav" href="nav.xhtml" properties="nav" media-type="application/xhtml+xml"/><item id="one" href="one.xhtml" media-type="application/xhtml+xml"/><item id="two" href="two.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="one"/><itemref idref="two"/></spine></package>')
    archive.writestr('EPUB/nav.xhtml','<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><body><nav epub:type="toc"><ol><li><a href="one.xhtml">Volume One</a><ol><li><a href="two.xhtml#target">Nested Chapter</a></li></ol></li></ol></nav></body></html>')
    archive.writestr('EPUB/one.xhtml','<html xmlns="http://www.w3.org/1999/xhtml"><body><p>Start chapter</p></body></html>')
    archive.writestr('EPUB/two.xhtml','<html xmlns="http://www.w3.org/1999/xhtml"><body><p id="target">Nested chapter text</p></body></html>')
files['epub']=epub.getvalue()
def preview_image(red):
    def chunk(kind, data):
        return struct.pack('>I',len(data))+kind+data+struct.pack('>I',zlib.crc32(kind+data))
    return (b'\x89PNG\r\n\x1a\n'+chunk(b'IHDR',struct.pack('>IIBBBBB',1,1,8,2,0,0,0))+
            chunk(b'IDAT',zlib.compress(bytes([0,red,0,0])))+chunk(b'IEND',b''))

comic=io.BytesIO()
with tarfile.open(fileobj=comic,mode='w:gz') as archive:
    for number in (10,2):
        image=preview_image(number)
        info=tarfile.TarInfo(f'Page {number}.png')
        info.size=len(image)
        archive.addfile(info,io.BytesIO(image))
files['cbt']=comic.getvalue()
preview=io.BytesIO()
with zipfile.ZipFile(preview,'w') as archive:
    archive.writestr('00001.png',preview_image(2))
    archive.writestr('00002.png',preview_image(10))
files['cbz']=preview.getvalue()
items = []
for i, (fmt, data) in enumerate(files.items(), 1):
    kind = 'track' if fmt == 'mp3' else 'book'
    item = dict(key=f'{kind}-{i}', kind=kind, title=fmt+' example', format=fmt, reader=reader,
                id=i, record=dict(Position=0, Revision=2, ContentVersion='v1'), saved=i, tags=[])
    if isinstance(data, list):
        item['offsets'] = [0,1,2]
    if fmt in ('cbt','cbz'):
        item.update(kind='local',key=f'local-{i}')
    if fmt=='chm':
        item['titles']=['Opening','Second chapter']
        item['outline']=[{'title':'Volume','children':[{'title':'Opening','index':0},
            {'title':'Intra-chapter anchor','index':1,'fragment':'paragraph-40'}]}]
    if fmt=='webm':
        item['media']=True
        item.update(subtitle=True,subtitleLabel='Primary language',subtitles=[{'index':0,'label':'Alternate language'}])
        item['record'].update(Position=2, Progress=16)
    items.append(item)


def serve(route):
    path = route.request.url.split('.test/')[1]
    if path.startswith('sub/book-7'):
        label='Alternate caption' if '?index=' in path else 'Primary caption'
        return route.fulfill(body=f'WEBVTT\n\n00:00:03.000 --> 00:00:06.000\n{label}\n',content_type='text/vtt')
    if path.startswith('local/'):
        fmt = items[int(path.split('-')[1].split('?')[0])-1]['format']
        content = files[fmt]
        if isinstance(content, list):
            content = content[int(path.split('=')[1])]
        if fmt=='webm':
            start=route.request.headers.get('range')
            if start:
                first,last=start.removeprefix('bytes=').split('-',1)
                first,last=int(first),min(int(last or len(content)-1),len(content)-1)
                return route.fulfill(status=206, body=content[first:last+1], content_type='video/webm',
                                     headers={'Content-Range':f'bytes {first}-{last}/{len(content)}','Accept-Ranges':'bytes'})
            return route.fulfill(body=content,content_type='video/webm',headers={'Accept-Ranges':'bytes'})
        return route.fulfill(body=content,content_type='text/plain')
    if path=='appearance.css':return route.fulfill(path=ROOT/'frontend/src/styles/appearance.css',content_type='text/css')
    if path=='autoScroll.js':return route.fulfill(path=ROOT/'frontend/src/lib/autoScroll.js',content_type='text/javascript')
    if path=='readerZoom.js':return route.fulfill(path=ROOT/'frontend/src/lib/readerZoom.js',content_type='text/javascript')
    if path=='readingTools.js':return route.fulfill(path=ROOT/'frontend/src/lib/readingTools.js',content_type='text/javascript')
    file = (BUNDLES if path.startswith('vendor/') or path=='prose-reader.js' else ASSETS) / path
    if not file.is_file():
        return route.abort()
    route.fulfill(path=file,content_type='text/html' if path.endswith('.html') else 'text/javascript')


def spoken(page,text):
    for _ in range(100):
        if page.evaluate("text=>sent.some(m=>m.action==='speak'&&m.text===text)",text):return
        time.sleep(.05)
    raise AssertionError(page.evaluate('sent.slice(-5)'))

with sync_playwright() as p, p.chromium.launch() as browser:
    page = browser.new_page(viewport={'width':360,'height':740})
    errors = []
    page.on('pageerror',lambda e: errors.append(str(e)))
    page.route('**/*',serve)
    page.add_init_script('window.items='+json.dumps(items)+''';window.sent=[];
      window.OfflineHost={postMessage(s){let msg=JSON.parse(s);sent.push(msg);
      if(msg.action==='list')queueMicrotask(()=>this.onmessage({data:JSON.stringify({items,free:12345,used:54321})}));}}''')
    page.goto('https://offline.test/offline.html')
    page.set_default_timeout(20000)
    page.get_by_text('md example',exact=True).click()
    page.get_by_text('Demo heading',exact=True).wait_for()
    assert page.evaluate("getComputedStyle(document.documentElement).getPropertyValue('--accent').trim()")=='#246151'
    zoom=page.get_by_role('group',name='阅读缩放')
    zoom.get_by_role('button',name='放大',exact=True).click()
    zoom.get_by_role('button',name='当前缩放 110%，恢复至 100%').click()
    assert zoom.get_by_role('button',name='当前缩放 100%，恢复至 100%').is_visible()
    assert page.evaluate("document.documentElement.scrollWidth===innerWidth")
    page.once('dialog',lambda dialog: dialog.accept('[match].'))
    page.get_by_role('button',name='查找',exact=True).click()
    page.get_by_text('本批 100 处',exact=True).wait_for()
    page.get_by_role('button',name='继续搜索').click()
    page.get_by_text('本批 1 处',exact=True).wait_for()
    page.get_by_role('button',name='关闭',exact=True).click()
    page.get_by_text('设置',exact=True).click()
    page.get_by_label('屏幕亮度').evaluate("""el=>{el.value=62;el.dispatchEvent(new Event('change',{bubbles:true}));}""")
    assert page.evaluate("sent.filter(x=>x.action==='readingBrightness').at(-1)?.value") == 0.62
    page.get_by_role('button',name='跟随系统').click()
    assert page.evaluate("sent.filter(x=>x.action==='readingBrightness').at(-1)?.value") == -1
    page.get_by_label('阅读主题').select_option('custom')
    assert page.locator('dialog input[type=color]').first.is_visible()
    font=Path('/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf')
    if font.exists():
        page.locator('dialog input[type=file]').set_input_files(font)
        page.get_by_text('移除字体',exact=True).click()
        page.get_by_text('移除字体',exact=True).wait_for(state='hidden')
    page.get_by_text('关闭',exact=True).click()
    for name,content in [('csv','2'),('txt','Part two'),('chm','chapter two'),('docx','Offline document')]:
        page.locator('#back').click()
        page.get_by_text(name+' example',exact=True).click()
        if name=='txt':
            page.get_by_text('Part one',exact=True).wait_for()
            page.get_by_text('设置',exact=True).click()
            page.get_by_text('后台朗读或继续',exact=True).click()
            page.wait_for_function("() => sent.some(m=>m.action==='narrationBookmark')")
            page.evaluate("""()=>{
              const request=sent.filter(m=>m.action==='narrationBookmark').at(-1).request;
              let hash=2166136261;
              for(const c of 'Part two')hash=Math.imul(hash^c.charCodeAt(0),16777619);
              OfflineHost.onmessage({data:JSON.stringify({action:'narrationBookmark',request,
                cursor:{index:1,offset:0,fingerprint:String(hash>>>0)}})});
            }""")
            page.wait_for_function("() => sent.some(m=>m.action==='narrationQueue')")
            request=page.evaluate("sent.find(m=>m.action==='narrationQueue')")
            assert request['version']=='v1' and [part['text'] for part in request['parts']]==['Part two'],request
            assert page.get_by_text('Part one',exact=True).is_visible()
            page.get_by_text('设置',exact=True).click()
            page.get_by_text('停止后台朗读',exact=True).click()
            assert page.evaluate("sent.some(m=>m.action==='narrationStop')")
            print('PASS Android background narration prepares the saved section without moving the reader')
            page.get_by_text('从本章连续朗读',exact=True).click()
            spoken(page,'Part one')
            page.evaluate("OfflineHost.onmessage({data:JSON.stringify({action:'speechDone',token:sent.find(m=>m.text==='Part one').token,ok:true})})")
            spoken(page,'Part two')
            page.get_by_text('设置',exact=True).click()
            page.get_by_text('停止朗读',exact=True).click()
            page.get_by_text('继续上次朗读',exact=True).click()
            page.wait_for_function("() => sent.filter(m=>m.action==='speak'&&m.text==='Part two').length===2")
            assert page.evaluate("sent.filter(m=>m.action==='speak'&&m.text==='Part one').length")==1
            page.evaluate("OfflineHost.onmessage({data:JSON.stringify({action:'speechDone',token:sent.filter(m=>m.action==='speak'&&m.text==='Part two').at(-1).token,ok:true})})")
            page.wait_for_function("() => !localStorage.getItem('wackybooks:shelf:'+items[2].reader+':book-3:narration-offline')")
            print('PASS interrupted offline narration resumes from its saved section')
            page.get_by_role('button',name='目录',exact=True).click()
            page.get_by_label('章节或页码').fill('2')
            page.get_by_role('button',name='前往',exact=True).click()
            page.get_by_text('Part two',exact=True).wait_for()
        elif name=='chm':
            page.get_by_role('button',name='设置',exact=True).click()
            page.get_by_label('翻页手势').select_option('custom')
            page.get_by_label('点击区宽度').select_option('20')
            page.get_by_label('左侧动作').select_option('next')
            page.get_by_label('右侧动作').select_option('none')
            page.get_by_role('button',name='关闭',exact=True).click()
            chapter=page.locator('main .article')
            chapter.get_by_text('chapter one',exact=True).wait_for()
            chapter.evaluate("""el=>{
              window.tapChapter=(ratio,dy=0)=>{
                const target=el.querySelector('p'),box=el.parentElement.getBoundingClientRect();
                const at={identifier:1,target,clientX:box.left+box.width*ratio,clientY:box.top+20};
                const start=new Touch(at),end=new Touch({...at,clientY:at.clientY+dy});
                target.dispatchEvent(new TouchEvent('touchstart',{bubbles:true,touches:[start]}));
                target.dispatchEvent(new TouchEvent('touchend',{bubbles:true,changedTouches:[end]}));
              };
              tapChapter(.95);tapChapter(.5);tapChapter(.08,60);
            }""")
            assert chapter.get_by_text('chapter one',exact=True).is_visible()
            page.evaluate("tapChapter(.17)")
            print('PASS custom touch zones, disabled edge, center and vertical drag')
            page.get_by_role('button',name='目录',exact=True).click()
            page.locator("dialog .outline [aria-current='location']").get_by_text('Intra-chapter anchor',exact=True).wait_for()
            page.get_by_role('button',name='Intra-chapter anchor',exact=True).click()
            target=chapter.get_by_text('Offline paragraph 040',exact=False)
            key='wackybooks:progress:'+reader+':offline-book-4'
            page.wait_for_function("key=>JSON.parse(localStorage.getItem(key))?.data.Locator.Anchor==='paragraph-40'",arg=key)
            before=page.evaluate("key=>JSON.parse(localStorage.getItem(key)).data.MutationID",key)
            target.evaluate("""el=>{const main=el.closest('main');
              main.scrollTop+=el.getBoundingClientRect().top-main.getBoundingClientRect().top+8;}""")
            page.wait_for_function("""([key,before])=>{const data=JSON.parse(localStorage.getItem(key))?.data;
                return data?.MutationID!==before&&data?.Locator.Text?.Offset>0;}""",arg=[key,before])
            saved=page.evaluate("key=>JSON.parse(localStorage.getItem(key)).data",key)
            page.locator('#back').click()
            page.evaluate("localStorage.setItem('wackybooks-reader-zoom','150')")
            page.set_viewport_size({'width':550,'height':740})
            page.get_by_text('chm example',exact=True).click()
            target.wait_for()
            assert abs(target.evaluate("""el=>el.getBoundingClientRect().top-
              el.closest('main').getBoundingClientRect().top""")) < 90
            assert page.evaluate("key=>JSON.parse(localStorage.getItem(key)).data",key)==saved
            page.set_viewport_size({'width':360,'height':740})
            page.evaluate("localStorage.setItem('wackybooks-reader-zoom','100')")
            print('PASS offline CHM resumes at the same paragraph after reflow')
        page.get_by_text(content,exact=True).first.wait_for()
    assert page.evaluate("JSON.parse(localStorage.getItem('wackybooks:progress:'+'a'.repeat(32)+':offline-book-3')).data.Position") == 1
    page.locator('#back').click()
    page.get_by_text('epub example',exact=True).click()
    page.get_by_role('button',name='目录',exact=True).click()
    page.locator('dialog .outline summary').get_by_text('Volume One',exact=True).wait_for()
    page.get_by_role('button',name='Nested Chapter',exact=True).click()
    page.locator('footer').get_by_text('2 / 2').wait_for()
    page.get_by_role('button',name='目录',exact=True).click()
    page.locator("dialog .outline button[aria-current='location']").get_by_text('Nested Chapter',exact=True).wait_for()
    page.get_by_role('button',name='关闭',exact=True).click()
    page.locator('#back').click()
    print('PASS offline nested EPUB and CHM directory, current chapter, and numeric TXT fallback')
    for name in ('cbt','cbz'):
        page.get_by_text(name+' example',exact=True).click()
        page.locator('footer').get_by_text('1 / 2').wait_for()
        page.get_by_role('button',name='下一页',exact=True).click()
        page.locator('footer').get_by_text('2 / 2').wait_for()
        page.locator('#back').click()
    ordered=page.evaluate("""async () => {
      const {comic}=await import('/documents.js'),{JSZip}=await import('/vendor/readers/prose.js');
      const cbz=await comic(await fetch('/local/local-9'),new AbortController().signal);
      const zip=await JSZip.loadAsync(await cbz.arrayBuffer());
      return [...await zip.file('00001.png').async('uint8array')];
    }""")
    assert bytes(ordered)==preview_image(2)
    print('PASS gzip CBT direct reading in natural order and offline reading of converted CBZ')
    page.locator('input[type=search]').fill('mp3')
    assert page.locator('article').count() == 1
    page.get_by_text('mp3 example',exact=True).click()
    assert page.evaluate("sent.some(x=>x.command?.action==='load'&&x.command.queue[0]===5)")
    page.get_by_text('下一首',exact=True).click()
    assert page.evaluate("sent.at(-1).command.delta") == 1
    page.locator('#back').click()
    page.locator('input[type=search]').fill('')
    page.evaluate("""() => {
      window.reply = (msg,record) => OfflineHost.onmessage({data:JSON.stringify({action:msg.action==='pull'?'pulled':'synced',request:msg.request,key:msg.key||msg.kind+'-'+msg.id,record})});
      window.syncs=()=>sent.filter(x=>x.action==='sync');
      window.lastSync=()=>syncs().at(-1);
      window.answer=record=>reply(lastSync(),record);
      // A failed time upload must not prevent a later bookmark from being sent.
      answer(null);
      while(lastSync()?.data?.Visit && !lastSync().done){lastSync().done=true;answer({ok:true});}
    }""")
    page.reload()
    page.get_by_text('md example',exact=True).wait_for()
    page.evaluate("""() => {
      window.reply = (msg,record) => OfflineHost.onmessage({data:JSON.stringify({action:msg.action==='pull'?'pulled':'synced',request:msg.request,key:msg.key||msg.kind+'-'+msg.id,record})});
      window.lastSync=()=>sent.filter(x=>x.action==='sync').at(-1);
      window.answer=record=>reply(lastSync(),record);
      for(let i=0;i<12&&lastSync()&&!lastSync().done;i++) {lastSync().done=true;answer(null);}
      reply(sent.find(x=>x.action==='pull'),{version:'v1',favorite:true,tags:['旅行'],marks:[{UID:'saved-note',Revision:2,Note:'原笔记',Position:0,ContentVersion:'v1'}]});
    }""")
    card=page.locator('article').filter(has_text='md example')
    card.get_by_text('旅行').wait_for()
    card.get_by_text('★ 已收藏').click()
    assert page.evaluate('lastSync().data.Favorite===false')
    page.evaluate('answer({ok:true,favorite:false,tags:["旅行"]})')
    page.once('dialog',lambda d:d.accept('旅行，历史'))
    card.get_by_text('标签').click()
    assert page.evaluate('lastSync().data.Add')==['历史']
    page.evaluate('answer({ok:true,favorite:false,tags:["旅行","历史"]})')
    card.get_by_text('md example').click()
    page.get_by_text('书签',exact=True).click()
    page.get_by_text('原笔记').wait_for()
    page.get_by_text('编辑',exact=True).click()
    page.locator('textarea').fill('本机修改')
    page.get_by_text('保存',exact=True).click()
    page.get_by_text('关闭',exact=True).click()
    page.evaluate("window.dispatchEvent(new Event('online'))")
    assert page.evaluate('lastSync().data.Note')=='本机修改'
    page.evaluate("answer({current:{Revision:3,Note:'服务器修改'}})")
    page.get_by_text('另存本机副本').click()
    assert page.evaluate("lastSync().data.UID!=='saved-note' && lastSync().data.Revision===0")
    page.evaluate('answer({ok:true,mark:{Revision:1}})')
    page.locator('#back').click()
    page.get_by_text('管理',exact=True).click()
    page.locator('article input[type=checkbox]').first.check()
    page.once('dialog',lambda d:d.accept())
    page.get_by_text('重新下载',exact=True).click()
    assert page.evaluate("sent.some(x=>x.action==='batch' && !x.remove && x.keys.length===1)")
    # Simulate a pending edit from a replaced file. A failed download leaves the
    # old edit in place. The new file must be opened from its own reading record.
    page.evaluate("""() => {
      localStorage.clear();
      const entry=items[2];
      const key='wackybooks:progress:'+entry.reader+':offline-'+entry.key;
      localStorage.setItem(key,JSON.stringify({kind:'book',id:entry.id,
        data:{ID:entry.id,ReaderKey:entry.reader,ContentVersion:'v1',BaseRevision:2,
          MutationID:'old-location',Position:1,Progress:50,Locator:{V:1,Ratio:0.5}}}));
      entry.outdated=true;
      OfflineHost.onmessage({data:JSON.stringify({items,free:12345,used:54321})});
    }""")
    card=page.locator('article').filter(has_text='txt example')
    card.get_by_text('处理版本冲突',exact=True).click()
    page.locator('dialog').get_by_text('旧版停在 第 2 节',exact=False).wait_for()
    page.get_by_text('下载新版文件',exact=True).click()
    assert page.evaluate("sent.some(x=>x.action==='batch'&&!x.remove&&x.keys[0]==='book-3')")
    card.get_by_text('处理版本冲突',exact=True).click()
    assert page.get_by_text('打开新版并重新定位',exact=True).count()==0
    page.get_by_text('关闭',exact=True).click()
    page.evaluate("""() => {
      const entry=items[2];
      entry.outdated=false;
      entry.record={Position:0,Revision:4,ContentVersion:'v2'};
      OfflineHost.onmessage({data:JSON.stringify({items,free:12345,used:54321})});
    }""")
    card.get_by_text('txt example',exact=True).click()
    page.get_by_text('打开新版并重新定位',exact=True).click()
    page.get_by_text('Part one',exact=True).wait_for()
    page.locator('main').get_by_text('旧版停在 第 2 节',exact=False).wait_for()
    page.locator('#next').click()
    page.get_by_text('Part two',exact=True).wait_for()
    assert page.evaluate("""() => {
      const data=JSON.parse(localStorage.getItem('wackybooks:progress:'+items[2].reader+':offline-book-3')).data;
      return data.ContentVersion==='v2' && data.BaseRevision===4 && data.Position===1 && data.Locator.Ratio===1;
    }""")
    page.locator('#back').click()
    page.evaluate("""() => {
      const track=items[4];
      track.pending={ReaderKey:track.reader,Position:13,ContentVersion:'v1',MutationID:'old-audio'};
      track.record=track.conflict={Revision:4,ContentVersion:'v2',Position:1,Duration:60};
      OfflineHost.onmessage({data:JSON.stringify({items,free:12345,used:54321})});
    }""")
    track=page.locator('article').filter(has_text='mp3 example')
    track.get_by_text('处理版本冲突',exact=True).click()
    page.get_by_text('打开新版并重新定位',exact=True).click()
    assert page.evaluate("sent.some(x => x.action==='resolveTrack' && x.version==='v2' && x.mutation==='old-audio')")
    assert not page.locator('main').get_by_text('旧版停在 0:13',exact=False).count()
    page.evaluate("""() => {
      delete items[4].pending;
      delete items[4].conflict;
      OfflineHost.onmessage({data:JSON.stringify({action:'trackResolved',id:5,ok:true,mutation:'old-audio'})});
    }""")
    page.locator('main').get_by_text('旧版停在 0:13',exact=False).wait_for()
    assert page.evaluate("sent.some(x=>x.command?.action==='load'&&x.command.id===5&&x.command.autoplay===false)")
    assert not errors, errors
    print('PASS offline shelf, Markdown, CSV, DOCX, chunked text, CHM, audio queue, favorites, tags, note conflicts, batch downloads and version conflict recovery')

    # Use a fresh shelf so that startup restores the server position.
    page.evaluate("localStorage.clear()")
    page.reload()
    page.evaluate("""() => {
      const entry=items[0];
      const pending={ID:1,ReaderKey:entry.reader,UID:'previous-note',Revision:3,Note:'旧版笔记',Quote:'Some text',Offset:300,Position:2,ContentVersion:'v1'};
      localStorage.setItem('wackybooks:offline:'+entry.reader+':note-'+pending.UID,JSON.stringify(pending));
      entry.marks=[];
      window.noteReply=(data)=>{const m=sent.filter(x=>x.action==='sync'&&x.data.UID).at(-1);
        OfflineHost.onmessage({data:JSON.stringify({action:'synced',key:m.key,request:m.request,record:data})});};
      OfflineHost.onmessage({data:JSON.stringify({items,free:12345,used:54321})});
      noteReply({version:'v2',current:{},error:'文件已更新'});
    }""")
    page.get_by_text('《md example》笔记需要重新定位',exact=True).wait_for()
    page.get_by_text('下载新版文件',exact=True).click()
    assert page.evaluate("sent.some(x=>x.action==='batch'&&x.keys[0]==='book-1')")
    page.evaluate("""() => {
      items[0].record={Position:0,Revision:4,ContentVersion:'v2'};
      OfflineHost.onmessage({data:JSON.stringify({items,free:12345,used:54321})});
    }""")
    page.get_by_text('md example',exact=True).click()
    page.get_by_text('Demo heading').wait_for()
    page.get_by_text('书签',exact=True).click()
    page.get_by_text('移到当前位置',exact=True).click()
    page.get_by_text('确认迁移',exact=True).click()
    page.get_by_text('关闭',exact=True).click()
    page.evaluate("""() => {
      for(const m of sent.filter(x=>x.action==='sync'&&x.data.Visit)){
        OfflineHost.onmessage({data:JSON.stringify({action:'synced',key:m.key,request:m.request,record:{ok:true}})});
      }
    }""")
    page.wait_for_function("()=>sent.some(x=>x.action==='sync'&&x.data.UID==='previous-note'&&x.data.ContentVersion==='v2')")
    moved=page.evaluate("sent.find(x=>x.action==='sync'&&x.data.UID==='previous-note'&&x.data.ContentVersion==='v2').data")
    assert (moved['Revision'],moved['ContentVersion'],moved['Quote'],moved['Offset']) == (3,'v2','Some text',0)
    page.evaluate("noteReply({ok:true,mark:{Revision:4}})")
    page.get_by_text('书签',exact=True).click()
    assert page.get_by_text('跳转',exact=True).is_enabled()
    page.get_by_text('关闭',exact=True).click()
    page.locator('#back').click()
    print('PASS queued offline note retained and relocated after file replacement')
    page.evaluate("localStorage.clear()")
    page.reload()
    page.evaluate("""() => {
      items[0].lists={'长篇':true,'待看':false};
      items[4].lists={'长篇':false,'待看':true};
      window.listReply=(data)=>{const m=sent.filter(x=>x.action==='sync'&&x.data.ListMembership).at(-1);
        OfflineHost.onmessage({data:JSON.stringify({action:'synced',key:m.key,request:m.request,record:data})});};
      OfflineHost.onmessage({data:JSON.stringify({items,free:12345,used:54321})});
    }""")
    page.get_by_label('收藏清单筛选').select_option('待看')
    assert page.locator('article').count()==1
    page.get_by_text('mp3 example',exact=True).wait_for()
    page.get_by_text('收藏清单',exact=True).click()
    page.get_by_label('长篇',exact=True).check()
    page.get_by_label('待看',exact=True).uncheck()
    page.get_by_text('保存清单',exact=True).click()
    assert page.locator('article').count()==0
    page.get_by_label('收藏清单筛选').select_option('长篇')
    assert page.locator('article').count()==2
    page.wait_for_function("()=>sent.some(x=>x.action==='sync'&&x.data.ListMembership)")
    assert page.evaluate("sent.filter(x=>x.action==='sync').at(-1).data.ListMembership")=={'长篇':True,'待看':False}
    page.evaluate("listReply({error:'收藏清单已删除或不可用',missingList:'待看'})")
    assert page.evaluate("sent.filter(x=>x.action==='sync').at(-1).data.ListMembership")=={'长篇':True}
    page.evaluate("listReply({ok:true,favorite:false,tags:[],lists:{'长篇':true}})")
    assert page.evaluate("!Object.keys(localStorage).some(k=>k.endsWith('collection-track-5'))")
    page.locator('article').filter(has_text='mp3 example').get_by_text('收藏清单',exact=True).click()
    page.get_by_label('长篇',exact=True).uncheck()
    page.get_by_text('保存清单',exact=True).click()
    page.wait_for_function("()=>sent.some(x=>x.action==='sync'&&x.data.ListMembership?.['长篇']===false)")
    page.evaluate("listReply({error:'资源版本已变更',version:'v2'})")
    page.get_by_text('移出清单 长篇',exact=True).wait_for()
    page.get_by_text('应用到新版',exact=True).click()
    assert page.evaluate("sent.filter(x=>x.action==='sync').at(-1).data.ContentVersion")=='v2'
    assert page.evaluate("sent.filter(x=>x.action==='sync').at(-1).data.ListMembership")=={'长篇':False}
    page.evaluate("listReply({ok:true,favorite:false,tags:[],lists:{'长篇':false}})")
    print('PASS offline custom list filter, track membership and replay after list deletion')
    page.evaluate("localStorage.clear()")
    page.reload()
    open_video=lambda: page.get_by_text('webm example',exact=True).click()
    key='wackybooks:progress:'+reader+':offline-book-7'
    def saved_video():
        return page.evaluate("key=>JSON.parse(localStorage.getItem(key))?.data",key)
    def settled(at):
        page.wait_for_function("""at=>{const v=document.querySelector('video');
            return v?.readyState>=2&&!v.seeking&&Math.abs(v.currentTime-at)<0.1}""",arg=at)

    open_video()
    settled(2)
    assert saved_video() is None  # automatic resume cannot make an edit
    page.locator('video').evaluate("el=>el.currentTime=6")
    settled(6)
    assert saved_video()['Position']==6  # seek before the first play
    page.locator('video').evaluate("el=>el.currentTime=8")
    page.reload()  # pagehide can precede seeked
    open_video()
    settled(8)
    assert saved_video()['ContentVersion']=='v1'
    page.locator('video').evaluate("""el=>{
        el.currentTime=5;
        document.querySelector('#back').click();
    }""")
    assert saved_video()['Position']==5
    open_video()
    settled(5)
    page.get_by_text('原生播放',exact=True).click()
    assert page.evaluate("sent.filter(x=>x.action==='video').at(-1).position")==5
    page.evaluate("""() => {
      window.videoState=(position,progress,closed=false)=>OfflineHost.onmessage({data:JSON.stringify({type:'videoState',id:7,position,progress,closed})});
      videoState(10,83);
      OfflineHost.onmessage({data:JSON.stringify({action:'pause'})});
    }""")
    assert saved_video()['Position']==10
    page.evaluate("videoState(12,100,true)")
    settled(0)
    assert saved_video()['Progress']==100
    page.locator('#back').click()
    open_video()
    settled(0)
    assert saved_video()['Progress']==100
    page.get_by_text('原生播放',exact=True).click()
    assert page.evaluate("sent.filter(x=>x.action==='video').at(-1).position")==0
    page.evaluate("videoState(undefined,undefined,true)")  # opened but failed before playback
    assert saved_video()['Progress']==100
    page.locator('video').evaluate("el=>el.play()")
    page.wait_for_function("!document.querySelector('video').paused")
    page.locator('video').evaluate("el=>el.pause()")
    page.wait_for_function("key=>JSON.parse(localStorage.getItem(key))?.data.Progress<100",arg=key)
    page.locator('video').evaluate("el=>el.currentTime=4")
    settled(4)
    checkpoint=saved_video()
    page.get_by_text('原生播放',exact=True).click()
    page.evaluate("""() => OfflineHost.onmessage({data:JSON.stringify({type:'videoState',id:7,closed:true,offlineFailure:true})})""")
    page.evaluate("Object.defineProperty(navigator,'onLine',{configurable:true,get:()=>window.connected});window.connected=false")
    page.get_by_role('button',name='下载兼容副本').click()
    page.get_by_text('恢复网络后可下载兼容副本，当前副本会保留。').wait_for()
    assert not page.evaluate("sent.some(m=>m.action==='compatibleVideo')")
    page.evaluate('window.connected=true')
    page.get_by_role('button',name='下载兼容副本').click()
    page.evaluate("""() => {
      const sentRequest=sent.findLast(m=>m.action==='compatibleVideo');
      window.compatibleReply=(status,item,request=sentRequest.request)=>OfflineHost.onmessage({data:JSON.stringify({action:'compatibleVideo',key:sentRequest.key,request,status,item})});
      compatibleReply('ready',items[6],'outdated');
      compatibleReply('queued');
    }""")
    assert page.get_by_role('button',name='打开兼容副本').count()==0
    page.wait_for_function("() => sent.some(m=>m.action==='compatibleVideo'&&!m.enqueue)")
    page.evaluate("compatibleReply('ready',{...items[6],saved:100,format:'mp4',sdrFrom:'HLG'})")
    page.get_by_role('button',name='打开兼容副本').click()
    settled(4)
    assert saved_video()['Position']==checkpoint['Position']
    page.get_by_text('HDR 转 SDR · HLG',exact=True).wait_for()
    video=page.locator('video')
    assert video.evaluate('v=>Array.from(v.textTracks,t=>t.label)')==['Primary language','Alternate language']
    video.evaluate("""v=>{v.textTracks[0].mode='disabled';v.textTracks[1].mode='showing';}""")
    page.wait_for_function("() => document.querySelector('video').textTracks[1].activeCues?.[0]?.text==='Alternate caption'")
    print('PASS offline alternate text subtitle is selectable and displayed')
    print('PASS video decode fallback, connected-only compatibility download, stale reply isolation and position handoff')
    assert not errors, errors
    print('PASS paused video seek, page reload, immediate back, native handover and completed video replay')
    page.locator('#back').click()
    page.get_by_text('导入文件',exact=True).click()
    assert page.evaluate("sent.some(x=>x.action==='importLocal')")
    page.evaluate("""()=>{
      const entry=items[6];
      Object.assign(entry,{kind:'local',key:'local-7',title:'Imported WebM',record:{Position:0,ContentVersion:'local-7'}});
      OfflineHost.onmessage({data:JSON.stringify({items,free:12345,used:54321})});
    }""")
    page.get_by_text('Imported WebM',exact=True).click()
    settled(0)
    assert page.get_by_text('原生播放',exact=True).count()==0
    page.locator('video').evaluate("""el=>{
      el.currentTime=4;
      document.querySelector('#back').click();
    }""")
    page.get_by_text('Imported WebM',exact=True).click()
    settled(4)
    assert page.evaluate("()=>!sent.some(x=>x.action==='sync'&&x.data.ContentVersion==='local-7')")
    print('PASS local file picker request, WebM resume and local-only progress')

    page.locator('#back').click()
    page.evaluate("""()=>{
      const mb=1048576, base={reader:items[0].reader,format:'pdf',kind:'book',bytes:1,saved:1,tags:[]};
      const record={Position:2,Progress:100,ContentVersion:'v1',Revision:1};
      const copies=[
        {...base,key:'book-100',id:100,title:'Reclaimable',record,storageBytes:2*mb},
        {...base,key:'book-101',id:101,title:'Favorite',record,favorite:true,storageBytes:4*mb},
        {...base,key:'book-102',id:102,title:'Unfinished',record:{...record,Progress:50},storageBytes:mb},
        {...base,kind:'local',key:'local-103',id:103,title:'Import',record,storageBytes:mb},
        {...base,key:'book-106',id:106,title:'Legacy near-end PDF',record},
        {...base,key:'book-107',id:107,title:'Legacy last TXT chunk',format:'txt',offsets:[0,20,40],
          record:{...record,Position:1,Locator:{Ratio:0}}},
        {...base,key:'book-108',id:108,title:'Legacy rounded EPUB',format:'epub',record},
        {...base,key:'book-109',id:109,title:'Seeked video',format:'webm',media:true,record},
        {...base,key:'book-110',id:110,title:'Outdated PDF',record:{...record,ContentVersion:'v2'}},
        {...base,key:'track-111',id:111,title:'Near-end track',kind:'track',format:'mp3',record:{...record,Duration:60,Position:59}}
      ];
      for(const e of copies.filter(e=>['book-100','book-101','local-103','book-110'].includes(e.key)))
        localStorage.setItem('wackybooks:shelf:'+e.reader+':'+e.key,JSON.stringify({completedEnd:{version:'v1',position:2}}));
      const storage={items:copies,reader:base.reader,used:9*mb,free:10*mb,otherBytes:mb,
        volumes:[{label:'内部存储',used:9*mb,free:10*mb}]};
      window.cleanFixture=storage;
      localStorage.setItem('wackybooks:shelf:'+base.reader+':cleanup',JSON.stringify({cap:3,days:0}));
      const original=OfflineHost.postMessage;
      OfflineHost.postMessage=function(raw){
        const m=JSON.parse(raw);
        if(m.action!=='list')return original.call(this,raw);
        sent.push(m);
        queueMicrotask(()=>this.onmessage({data:JSON.stringify({...storage,afterClean:m.afterClean})}));
      };
      OfflineHost.onmessage({data:JSON.stringify(storage)});
    }""")
    cleanup=page.evaluate("sent.filter(x=>x.action==='cleanStorage').at(-1)")
    assert cleanup['entries']==[{'key':'book-100','saved':1}],cleanup
    page.evaluate("""()=>{
      cleanFixture.items.shift();cleanFixture.used-=2*1048576;
      OfflineHost.onmessage({data:JSON.stringify({action:'storageCleaned',removed:1,requested:1})});
    }""")
    page.get_by_text('已清理 1 项。',exact=True).wait_for()
    page.get_by_role('button',name='存储管理',exact=True).click()
    page.get_by_text('内部存储 · 已用 9.0 MB · 可用 10.0 MB',exact=True).wait_for()
    assert page.get_by_text('超过容量目标 4.0 MB。其余内容保留',exact=False).is_visible()
    assert page.get_by_role('button',name='清理 0 个已完成副本').is_disabled()
    assert not errors,errors
    print('PASS storage breakdown, selective cleanup, last-chunk protection, and remaining overage')
    page.get_by_role('button',name='关闭',exact=True).click()
    page.evaluate("""()=>{
      cleanFixture.items.push({...cleanFixture.items[0],key:'book-105',id:105,title:'Missing copy',integrity:'missing'});
      OfflineHost.onmessage({data:JSON.stringify({...cleanFixture,afterClean:true})});
    }""")
    page.get_by_role('button',name='管理',exact=True).click()
    page.locator('article').filter(has_text='Missing copy').get_by_role('checkbox').check()
    page.get_by_role('button',name='校验 1 项',exact=True).click()
    page.get_by_text('正在读取 1 项文件及附件…',exact=True).wait_for()
    assert page.evaluate("sent.filter(x=>x.action==='maintain').at(-1).keys")==['book-105']
    page.evaluate("""()=>{
      const {request}=sent.filter(x=>x.action==='maintain').at(-1);
      OfflineHost.onmessage({data:JSON.stringify({action:'maintained',request:'stale',results:{'book-105':'ok'}})});
      OfflineHost.onmessage({data:JSON.stringify({action:'maintained',request,results:{'book-105':'missing'}})});
    }""")
    page.get_by_text('Missing copy · 主文件缺失',exact=True).wait_for()
    page.once('dialog', lambda dialog: dialog.accept())
    page.get_by_role('button',name='重新下载 1 项',exact=True).click()
    repair=page.evaluate("sent.filter(x=>x.action==='batch').at(-1)")
    assert repair==dict(action='batch',keys=['book-105'],remove=False),repair
    assert not errors,errors
    print('PASS integrity review, stale result rejection and targeted repair')

    page.evaluate("""()=>{
      cleanFixture.items.push({...cleanFixture.items[0],key:'local-201',id:201,kind:'local',title:'Private import'});
      OfflineHost.onmessage({data:JSON.stringify({...cleanFixture,afterClean:true})});
    }""")
    if page.get_by_role('button',name='管理',exact=True).is_visible():
        page.get_by_role('button',name='管理',exact=True).click()
    private = page.locator('article').filter(has_text='Private import')
    private.get_by_role('checkbox').check()
    other = page.locator('article').filter(has_text='Missing copy')
    other.get_by_role('checkbox').check()
    seal_one = page.get_by_role('button',name='加密 1 项文件',exact=True)
    page.once('dialog',lambda d:d.dismiss())
    before = page.evaluate("sent.filter(m=>m.encrypt).length")
    seal_one.click()
    assert page.evaluate("sent.filter(m=>m.encrypt).length")==before
    page.once('dialog',lambda d:d.accept())
    seal_one.click()
    assert seal_one.is_disabled()
    page.get_by_text('正在加密 1 项离线文件…',exact=True).wait_for()
    assert page.evaluate("sent.filter(m=>m.encrypt).at(-1).keys")==['local-201']
    page.evaluate("""()=>{
      const {request}=sent.filter(m=>m.encrypt).at(-1);
      OfflineHost.onmessage({data:JSON.stringify({action:'maintained',request:'stale',results:{'local-201':'encrypted'}})});
      OfflineHost.onmessage({data:JSON.stringify({action:'maintained',request,results:{'local-201':'failed'}})});
    }""")
    page.get_by_text('已加密 0 / 1 项文件。',exact=True).wait_for()
    page.get_by_text('Private import · 加密未完成',exact=False).wait_for()
    page.get_by_role('button',name='关闭',exact=True).click()
    page.evaluate("OfflineHost.onmessage({data:JSON.stringify({...cleanFixture,afterClean:true})})")
    page.get_by_role('button',name='管理',exact=True).click()
    private.get_by_role('checkbox').check()
    page.once('dialog',lambda d:d.accept())
    seal_one.click()
    page.evaluate("""()=>{
      const {request}=sent.filter(m=>m.encrypt).at(-1);
      Object.assign(cleanFixture.items.find(e=>e.key==='local-201'),{vault:'encrypted',attachmentVault:'encrypted'});
      OfflineHost.onmessage({data:JSON.stringify({action:'maintained',request,results:{'local-201':'encrypted'}})});
    }""")
    page.get_by_text('已加密 1 / 1 项文件。',exact=True).wait_for()
    page.get_by_role('button',name='关闭',exact=True).click()
    page.evaluate("OfflineHost.onmessage({data:JSON.stringify({...cleanFixture,afterClean:true})})")
    private.get_by_text('已加密',exact=True).wait_for()
    assert not errors,errors
    print('PASS batch encryption confirmation, unavailable copy exclusion, failure and successful refresh')

    page.evaluate("""()=>{
      cleanFixture.volumes[0].id='internal';
      cleanFixture.volumes.push({id:'primary',label:'共享存储的应用目录',used:0,free:20*1048576});
      cleanFixture.items.forEach(e=>{e.volume='internal'});
      OfflineHost.onmessage({data:JSON.stringify({...cleanFixture,afterClean:true})});
    }""")
    page.get_by_role('button',name='管理',exact=True).click()
    page.locator('article').filter(has_text='Legacy near-end PDF').get_by_role('checkbox').check()
    page.locator('article').filter(has_text='Private import').get_by_role('checkbox').check()
    page.get_by_role('button',name='迁移 1 项',exact=True).click()
    assert page.get_by_label('目标存储卷').input_value()=='primary'
    page.get_by_role('button',name='开始迁移',exact=True).click()
    move=page.evaluate("sent.findLast(m=>m.action==='moveStorage')")
    assert move['destination']=='primary' and move['entries']==[dict(key='book-106',saved=1)],move
    page.evaluate("""request=>{
      OfflineHost.onmessage({data:JSON.stringify({action:'storageMoved',request:'stale',results:{'book-106':'moved'}})});
      OfflineHost.onmessage({data:JSON.stringify({action:'storageMoved',request,results:{'book-106':'space'}})});
    }""",move['request'])
    page.get_by_text('Legacy near-end PDF · 目标卷空间不足',exact=True).wait_for()
    page.get_by_role('button',name='关闭',exact=True).click()
    assert not errors,errors
    print('PASS storage migration destination, imported item exclusion, and failure feedback')

    page.evaluate("""()=>{
      const e={...items[0],kind:'local',key:'local-200',id:200,title:'Highlight sample',record:{Position:0,ContentVersion:'local-200'}};
      cleanFixture.items.push(e);
      // Serve the same Markdown fixture at the local import URL.
      OfflineHost.onmessage({data:JSON.stringify({...cleanFixture,afterClean:true})});
    }""")
    page.route('**/local/local-200',lambda route:route.fulfill(body=files['md'],content_type='text/plain'))
    page.get_by_text('Highlight sample',exact=True).click()
    page.get_by_text('Demo heading',exact=True).wait_for()
    offset=page.evaluate("""()=>{
      const p=document.querySelector('.article p'), leaf=p.querySelectorAll('strong')[1].firstChild;
      const range=document.createRange();range.setStart(leaf.parentNode.previousSibling,5);range.setEnd(leaf,4);
      const selected=getSelection();selected.removeAllRanges();selected.addRange(range);
      return selected.toString();
    }""")
    assert offset=='some text',offset
    page.get_by_role('button',name='记一笔').click()
    page.get_by_label('高亮颜色').select_option('mint')
    page.get_by_role('button',name='保存',exact=True).click()
    page.wait_for_function("""() => [...(CSS.highlights.get('wb-mint')||[])].some(
      r=>r.toString()==='some text'&&r.endContainer.parentElement===document.querySelectorAll('.article strong')[1])""")
    page.locator('#back').click()
    page.get_by_text('Highlight sample',exact=True).click()
    page.wait_for_function("() => CSS.highlights.get('wb-mint')?.size===1")
    page.get_by_role('button',name='书签',exact=True).click()
    page.get_by_role('button',name='编辑',exact=True).click()
    page.get_by_label('高亮颜色').select_option('rose')
    page.get_by_role('button',name='保存',exact=True).click()
    page.get_by_role('button',name='关闭',exact=True).click()
    page.wait_for_function("() => CSS.highlights.get('wb-rose')?.size===1&&CSS.highlights.get('wb-mint')?.size===0")
    assert not errors,errors
    print('PASS offline highlight across text nodes, repeat offset, reopen and recolor')

    page.evaluate("""async()=>{
      const {chapterTextLayers,paintHighlights}=await import('/readingTools.js');
      const frames=[0,1].map(i=>{
        const frame=document.createElement('iframe');document.body.append(frame);
        frame.contentDocument.body.textContent='Repeated excerpt';
        return frame;
      });
      try{
        const layers=chapterTextLayers(i=>frames[i].contentDocument,[0,1],'epub');
        const state=new Map();
        paintHighlights(state,layers,[{Position:1,Quote:'Repeated excerpt',Color:'mint',ContentVersion:'v1'}],'v1');
        if(frames[0].contentWindow.CSS.highlights.get('wb-mint').size!==0||
           frames[1].contentWindow.CSS.highlights.get('wb-mint').size!==1)throw Error('highlight crossed into the wrong chapter');
        paintHighlights(state,[],[]);
      }finally{frames.forEach(frame=>frame.remove());}
    }""")
    print('PASS duplicate quote isolation between mounted chapter documents')


    auto = browser.new_page(viewport={'width':360,'height':740})
    auto.route('**/*',serve)
    auto.add_init_script('window.items='+json.dumps(items)+";window.OfflineHost={postMessage(raw){\n      const m=JSON.parse(raw);\n      if(m.action==='list')queueMicrotask(()=>this.onmessage({data:JSON.stringify({items,free:100,used:10})}));\n    }};\n    ")
    auto.goto('https://offline.test/offline.html')
    auto.get_by_text('txt example',exact=True).click()
    auto.get_by_text('Part one',exact=True).wait_for()
    auto.get_by_role('button',name='设置',exact=True).click()
    auto.get_by_label('朗读速度',exact=True).select_option('0.5')
    auto.get_by_label('自动翻阅速度',exact=True).select_option('2')
    auto.get_by_role('button',name='自动翻阅',exact=True).click()
    auto.get_by_text('Part two',exact=True).wait_for()
    auto.wait_for_timeout(200)
    auto.get_by_role('button',name='设置',exact=True).click()
    assert auto.get_by_role('button',name='自动翻阅',exact=True).is_visible()
    assert auto.get_by_label('朗读速度',exact=True).input_value()=='0.5'
    assert auto.get_by_label('自动翻阅速度',exact=True).input_value()=='2'
    auto.reload()
    auto.get_by_text('txt example',exact=True).click()
    auto.get_by_text('Part two',exact=True).wait_for()
    auto.get_by_role('button',name='设置',exact=True).click()
    assert auto.get_by_label('自动翻阅速度',exact=True).input_value()=='2'
    assert auto.get_by_role('button',name='自动翻阅',exact=True).is_visible()
    auto.close()
    print('PASS offline automatic scrolling stops at the end and retains its own speed across reload')

    bound = browser.new_page(viewport={'width':360,'height':740})
    bound.route('**/*',serve)
    bound.route('**/local/local-301',lambda route:route.fulfill(body='Local standalone source',content_type='text/plain'))
    bound.add_init_script('window.initial='+json.dumps(items[2])+"""
      const original={...initial,id:301,key:'local-301',kind:'local',title:'Imported original',
        record:{Position:0,ContentVersion:'local-301',Revision:0},offsets:undefined};
      window.boundEntries=[original,initial];window.sent=[];
      window.deliver=()=>OfflineHost.onmessage({data:JSON.stringify({items:boundEntries,free:100,used:10})});
      window.OfflineHost={postMessage(raw){
        const m=JSON.parse(raw);sent.push(m);
        if(m.action==='list')queueMicrotask(deliver);
        if(m.action==='associate')queueMicrotask(()=>this.onmessage({data:JSON.stringify({action:'associated',key:m.key,entry:boundEntries[1]})}));
      }};
    """)
    bound.goto('https://offline.test/offline.html')
    original=bound.locator('article').filter(has_text='Imported original')
    bound.once('dialog',lambda d:d.accept('3'))
    original.get_by_role('button',name='关联',exact=True).click()
    bound.get_by_role('button',name='关联并保留在线进度').click()
    original.get_by_text('已关联服务器副本',exact=True).wait_for()
    bound.reload()
    original.get_by_text('已关联服务器副本',exact=True).wait_for()
    original.get_by_role('button',name='Imported original',exact=False).click()
    bound.get_by_text('Part one',exact=True).wait_for()
    bound.get_by_role('button',name='目录',exact=True).click()
    bound.get_by_label('章节或页码').fill('2')
    bound.get_by_role('button',name='前往',exact=True).click()
    bound.get_by_text('Part two',exact=True).wait_for()
    assert bound.evaluate("""()=>JSON.parse(localStorage.getItem('wackybooks:progress:'+initial.reader+':offline-book-3')).data.Position""")==1
    assert bound.evaluate("""()=>localStorage.getItem('wackybooks:shelf:'+initial.reader+':local-301:position')""") is None
    bound.locator('#back').click()
    bound.evaluate("""()=>{
      boundEntries[1].record={Position:0,ContentVersion:'v2',Revision:2};deliver();
    }""")
    original.get_by_text('关联副本不可用，将打开本机原件',exact=True).wait_for()
    with bound.expect_request('**/local/local-301'):
        original.get_by_role('button',name='Imported original',exact=False).click()
    bound.locator('#back').click()
    bound.once('dialog',lambda d:d.accept())
    original.get_by_role('button',name='解除关联',exact=True).click()
    assert bound.evaluate("""()=>JSON.parse(localStorage.getItem('wackybooks:shelf:'+initial.reader+':local-301')).association===null""")
    bound.close()
    print('PASS imported document binding survives reload, uses the server progress key, and preserves the original on version changes')
