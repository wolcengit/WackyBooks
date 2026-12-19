"""Exercise bundled offline assets with a simulated Android message channel."""
import json
import io
import time
import zipfile
from pathlib import Path
from playwright.sync_api import sync_playwright

ROOT = Path(__file__).resolve().parents[2]
ASSETS = ROOT / 'android/app/src/main/assets'
BUNDLES = ROOT / 'internal/webui/dist'
reader = 'a' * 32
files = {'md': '# Demo heading\n\nSome text', 'csv': 'A,B\n1,2', 'txt': ['Part one', 'Part two'],
         'chm': [json.dumps('<p>chapter one</p>'), json.dumps('<p>chapter two</p>')], 'mp3': ''}
document=io.BytesIO()
with zipfile.ZipFile(document,'w') as archive:
    archive.writestr('word/document.xml','<w:document xmlns:w="urn:w"><w:p><w:r><w:t>Offline document</w:t></w:r></w:p></w:document>')
files['docx']=document.getvalue()
items = []
for i, (fmt, data) in enumerate(files.items(), 1):
    kind = 'track' if fmt == 'mp3' else 'book'
    item = dict(key=f'{kind}-{i}', kind=kind, title=fmt+' example', format=fmt, reader=reader,
                id=i, record=dict(Position=0, Revision=2, ContentVersion='v1'), saved=i, tags=[])
    if isinstance(data, list):
        item['offsets'] = [0,1,2]
    items.append(item)


def serve(route):
    path = route.request.url.split('.test/')[1]
    if path.startswith('local/'):
        fmt = items[int(path.split('-')[1].split('?')[0])-1]['format']
        content = files[fmt]
        if isinstance(content, list):
            content = content[int(path.split('=')[1])]
        return route.fulfill(body=content,content_type='text/plain')
    if path=='readingTools.js':return route.fulfill(path=ROOT/'frontend/src/lib/readingTools.js',content_type='text/javascript')
    file = (BUNDLES if path.startswith('vendor/') else ASSETS) / path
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
    page.get_by_text('设置',exact=True).click()
    page.locator('dialog select').filter(has_text='自定义').select_option('custom')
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
            page.get_by_text('从本章连续朗读',exact=True).click()
            spoken(page,'Part one')
            page.evaluate("OfflineHost.onmessage({data:JSON.stringify({action:'speechDone',token:sent.find(m=>m.text==='Part one').token,ok:true})})")
            spoken(page,'Part two')
        elif name not in ('csv','docx'):
            page.locator('#next').click()
        page.get_by_text(content,exact=True).first.wait_for()
    assert page.evaluate("JSON.parse(localStorage.getItem('wackybooks:progress:'+'a'.repeat(32)+':offline-book-3')).data.Position") == 1
    page.locator('#back').click()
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
