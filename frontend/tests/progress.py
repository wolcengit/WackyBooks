"""Run from the repository root with Python Playwright and Chromium installed."""
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time
import wave
import zipfile

from playwright.sync_api import sync_playwright


def wait_for(fetch, condition):
    for _ in range(100):
        value = fetch()
        if condition(value):
            return value
        time.sleep(0.1)
    raise AssertionError(value)


def offline_pdf_handoff(browser, base, directory, book_id, reader, current, send, fetch):
    root = Path(__file__).resolve().parents[2]
    assets = root / "android/app/src/main/assets"
    page = browser.new_page(viewport={"width": 390, "height": 860})
    try:
        page.route("**/offline.html", lambda route: route.fulfill(path=assets / "offline.html"))
        page.route("**/offline.js", lambda route: route.fulfill(path=assets / "offline.js"))
        page.route("**/readingTools.js",lambda route: route.fulfill(
            path=root / "frontend/src/lib/readingTools.js",content_type="text/javascript"))
        page.route("**/autoScroll.js",lambda route: route.fulfill(
            path=root / "frontend/src/lib/autoScroll.js",content_type="text/javascript"))
        page.route("**/readerZoom.js",lambda route: route.fulfill(
            path=root / "frontend/src/lib/readerZoom.js",content_type="text/javascript"))
        page.route(f"**/local/book-{book_id}", lambda route: route.fulfill(path=directory / "demo.pdf"))
        item = {"key": f"book-{book_id}", "kind": "book", "id": book_id, "reader": reader,
                "format": "pdf", "title": "Offline PDF", "tags": [], "record": current}
        page.add_init_script(script=f"window.entry = {json.dumps(item)};" + """
          window.sent = [];
          window.connected = true;
          Object.defineProperty(navigator, 'onLine', {get: () => connected});
          window.deliver = data => OfflineHost.onmessage({data: JSON.stringify(data)});
          window.OfflineHost = {postMessage(raw) {
            const message = JSON.parse(raw);
            sent.push(message);
            if (message.action === 'list') queueMicrotask(() => deliver({items: [entry], used: 1, free: 100}));
          }};
        """)
        page.goto(base + "/offline.html", wait_until="networkidle")
        page.get_by_text("Offline PDF", exact=True).wait_for()
        pull = page.evaluate("sent.find(message => message.action === 'pull')")
        latest = fetch()
        # A progress-only server supplies no bookmarks, tags or favorites.
        page.evaluate("p => deliver(p)", {"action": "pulled", "request": pull["request"],
            "key": item["key"], "record": {"version": latest["ContentVersion"], "progress": latest}})
        page.evaluate("connected = false")
        page.get_by_text("Offline PDF", exact=True).click()
        page.wait_for_function("""() => document.querySelector('iframe')?.contentWindow
            .PDFViewerApplication?.isInitialViewSet""")
        frame = page.frames[1]
        assert frame.evaluate("PDFViewerApplication.page") == latest["Position"] + 1
        frame.evaluate("PDFViewerApplication.page += 1")
        next_position = latest["Position"] + 1
        page.wait_for_function("""position => Object.keys(localStorage).some(k =>
            k.includes(':offline-book-') && JSON.parse(localStorage.getItem(k)).data.Position === position)""",
            arg=next_position)
        page.locator("#back").click()
        page.get_by_text("Offline PDF", exact=True).wait_for()
        assert fetch()["Revision"] == latest["Revision"]
        assert not page.evaluate("sent.some(message => message.action === 'sync')")
        page.evaluate("connected = true; window.dispatchEvent(new Event('online'))")
        # Relay the host requests to the real service, including any preceding time receipt.
        seen = 0
        for _ in range(4):
            page.wait_for_function("n => sent.filter(m => m.action === 'sync').length > n", arg=seen)
            message = page.evaluate("n => sent.filter(m => m.action === 'sync')[n]", seen)
            seen += 1
            payload = message["data"]
            is_time = "Visit" in payload
            result = send("/api/offline/time" if is_time else "/api/reading?sync=1", payload)
            assert result.ok, result.text()
            page.evaluate("p => deliver(p)", {"action": "synced", "key": message["key"],
                "request": message["request"], "record": result.json()})
            if not is_time:
                assert payload["BaseRevision"] == latest["Revision"]
                assert payload["Position"] == next_position
                break
        else:
            raise AssertionError("missing offline PDF position upload")
        assert fetch()["Position"] == next_position
        page.wait_for_function("!Object.keys(localStorage).some(k => k.includes(':offline-book-'))")
        page.evaluate("connected = false")
        page.get_by_text("Offline PDF",exact=True).click()
        frame=page.frames[1]
        page.get_by_role('button',name='设置',exact=True).click()
        page.get_by_label('PDF 显示方式').select_option('page-width')
        frame.wait_for_function("() => PDFViewerApplication.pdfViewer.currentScaleValue==='page-width'")
        page.get_by_role('button',name='关闭',exact=True).click()
        layer=f'.page[data-page-number="{next_position+1}"] .textLayer span'
        frame.locator(layer).first.wait_for()
        frame.locator(layer).first.evaluate("""el=>{
            const range=document.createRange();range.selectNodeContents(el);
            getSelection().removeAllRanges();getSelection().addRange(range);
        }""")
        page.get_by_role('button',name='记一笔').click()
        page.get_by_label('高亮颜色').select_option('rose')
        page.get_by_role('button',name='保存',exact=True).click()
        frame.wait_for_function("() => CSS.highlights.get('wb-rose')?.size===1")
        assert frame.evaluate("() => [...CSS.highlights.get('wb-rose')][0].startContainer.parentElement.closest('.page').dataset.pageNumber")==str(next_position+1)
        print('PASS offline PDF annotation uses the rendered page text layer')
        page.get_by_role('button',name='目录',exact=True).click()
        current=page.get_by_role('button',name=f'WackyBooks Page {next_position+1}',exact=True)
        current.wait_for()
        assert current.get_attribute('aria-current')=='location',page.locator('dialog').inner_text()
        page.get_by_role('button',name='WackyBooks Page 4',exact=True).click()
        frame.wait_for_function("() => PDFViewerApplication.page===4")
        print('PASS offline PDF outline highlights current page and follows bookmarks')
        key=f'wackybooks:shelf:{reader}:book-{book_id}'
        frame.evaluate("PDFViewerApplication.page=PDFViewerApplication.pagesCount")
        page.wait_for_function("key=>JSON.parse(localStorage.getItem(key))?.completedEnd?.position===11",arg=key)
        frame.evaluate("PDFViewerApplication.page=11")
        page.wait_for_function("key=>JSON.parse(localStorage.getItem(key))?.completedEnd===null",arg=key)
        print('PASS last PDF page records completion and navigating back clears it')

    finally:
        page.close()


def check_saved_username(page, base, password):
    username = page.locator("#username")
    secret = page.locator("#password")
    remember = page.get_by_role("checkbox", name="保存用户名")
    submit = page.locator("button[type=submit]")

    def logout():
        page.get_by_label("账户菜单：", exact=False).click()
        page.get_by_role("button", name="退出登录").click()
        username.wait_for()

    page.goto(base, wait_until="networkidle")
    assert username.input_value() == "Admin" and not username.is_editable()
    assert remember.count() == 0
    secret.fill(password)
    submit.click()
    page.wait_for_selector(".layout")
    logout()
    assert username.input_value() == "" and not remember.is_checked()
    username.fill("admin")
    remember.check()
    secret.fill(password)
    submit.click()
    page.wait_for_selector(".layout")
    logout()
    assert username.input_value() == "admin" and remember.is_checked()
    username.fill("unknown")
    secret.fill(password)
    submit.click()
    page.get_by_text("用户名或密码错误", exact=False).wait_for()
    page.reload(wait_until="networkidle")
    assert username.input_value() == "admin" and remember.is_checked()
    assert secret.input_value() == ""
    remember.uncheck()
    assert username.input_value() == "admin"
    page.reload(wait_until="networkidle")
    assert username.input_value() == "" and not remember.is_checked()
    username.fill("Admin")
    secret.fill(password)
    submit.click()
    page.wait_for_selector(".layout")
    print("PASS initial setup, saved username, failed login and opt-out")


def exercise(browser, base, directory):
    errors = []
    rejected = []
    password = secrets.token_urlsafe(16)
    setup = browser.new_page()
    setup.set_content("".join(
        f'<section style="break-after:page"><h1>WackyBooks Page {i}</h1></section>' for i in range(1, 13)))
    setup.pdf(path=directory / "demo.pdf", outline=True, tagged=True)
    (directory / "story.txt").write_text("A paragraph for cross-screen reading.\n" * 1500)
    (directory / "water.md").write_text("\n\n".join(
        f"Paragraph {n:03d} " + "The same passage wraps across more lines on a phone. " * (1 if n < 40 else 7)
        for n in range(90)))
    (directory / "zz-chunk.txt").write_text("".join(
        f"Line {n:05d} " + "A long chunked passage. " * 7 + "\n" for n in range(14000)))
    video = Path(__file__).resolve().parents[2] / "android/app/src/androidTest/assets/resume.webm"
    (directory / "resume.webm").write_bytes(video.read_bytes())
    with zipfile.ZipFile(directory / 'journey.epub', 'w') as epub:
        epub.writestr('mimetype', 'application/epub+zip')
        epub.writestr('META-INF/container.xml', '<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>')
        epub.writestr('book.opf', '<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="id">wb-journey</dc:identifier><dc:title>Journey</dc:title><dc:language>en</dc:language></metadata><manifest><item id="one" href="one.xhtml" media-type="application/xhtml+xml"/><item id="two" href="two.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="one"/><itemref idref="two"/></spine></package>')
        for name in ('one','two'):
            epub.writestr(name+'.xhtml', f'<html xmlns="http://www.w3.org/1999/xhtml"><head><title>{name}</title></head><body><p>Chapter {name} destination</p></body></html>')
    with wave.open(str(directory / "music.wav"), "wb") as audio:
        audio.setparams((1, 2, 8000, 0, "NONE", "NONE"))
        audio.writeframes(bytes(8000 * 2 * 90))
    for _ in range(100):
        try:
            if setup.request.get(base + "/api/session").ok:
                break
        except Exception:
            time.sleep(0.1)
    check_saved_username(setup, base, password)
    assert setup.request.post(base + "/api/library", data={
        "Name": "Progress test", "Directory": str(directory), "Kind": "mixed"}).ok
    wait_for(lambda: setup.request.get(base + "/api/scan/status").json(), lambda busy: not busy)
    books = setup.request.get(base + "/api/catalog?view=library&library=1").json()["books"]
    ids = {book["Format"]: book["ID"] for book in books if 'zz-chunk' not in book["Title"]}
    ids['chunk'] = next(book["ID"] for book in books if 'zz-chunk' in book["Title"])
    setup.close()

    def client(width):
        page = browser.new_page(viewport={"width": width, "height": 860}, has_touch=width < 600)
        def check_response(response):
            if response.status == 409 and "/api/reading" in response.url:
                rejected.append(response.request.post_data_json)
        page.on("response", check_response)
        page.on("pageerror", lambda error: errors.append(str(error)))
        page.goto(base, wait_until="networkidle")
        assert page.locator("#username").input_value() == ""
        page.locator("#username").fill("Admin")
        page.locator("#password").fill(password)
        page.locator("button[type=submit]").click()
        page.wait_for_selector(".layout")
        page.wait_for_load_state("networkidle")
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
        return page

    # A browser must retain ordinary web actions. Enhanced controls appear only
    # after the native host has announced its capabilities.
    pc, mobile = client(1366), client(390)
    assert not pc.get_by_text('下载本页到离线书架').count()
    app = browser.new_page(viewport={"width": 390, "height": 860}, has_touch=True)
    app.on("pageerror", lambda e: errors.append(str(e)))
    app.add_init_script("""window.sent=[];window.WackyBooksHost={postMessage(raw){
      const msg=JSON.parse(raw);sent.push(msg);
      const reply=data=>queueMicrotask(()=>this.onmessage({data:JSON.stringify(data)}));
      if(msg.type==='ready')reply({type:'client',capabilities:3,audioQueueSnapshot:true,version:'1.2.0',code:4,brightness:-1,periodicAlbums:sessionStorage.periodicAlbums==='1'});
      if(msg.type==='identity'&&sessionStorage.periodicAlbums==='1')reply({type:'subscriptionReady'});
      if(msg.type==='audioSnapshot')reply({type:'audioSnapshot',reader:msg.reader,request:msg.request,
        entries: msg.readOnly ? (window.audioEntries || []) : []});
      if(msg.type==='downloads')reply({type:'downloads',count:2,free:2048,used:100,wifi:false,
        tasks:[{key:'book-3',title:'Demo task',state:'running',done:512,size:1024,speed:64}]});
    }}""")
    app.goto(base)
    app.locator('#username').fill('Admin')
    app.locator('#password').fill(password)
    app.locator('button[type=submit]').click()
    app.wait_for_selector('.layout')
    app.get_by_role('button',name='保存离线').first.click()
    assert app.evaluate("sent.some(m=>m.type==='downloads' && m.action==='enqueue' && m.items[0].id>0)")
    app.get_by_role('button', name='多选').first.click()
    app.locator('dialog[open] input[type=checkbox]').first.check()
    app.get_by_text('跨页继续选',exact=True).first.click()
    app.get_by_role('button',name='多选').first.click()
    app.get_by_role('button',name='下载所选 1 项').click()
    app.goto(base+'/#device')
    app.get_by_text('Demo task').wait_for()
    app.get_by_role('button',name='暂停',exact=True).click()
    assert app.evaluate("sent.some(m=>m.type==='downloads' && m.action==='pause' && m.key==='book-3')")
    assert app.evaluate('document.documentElement.scrollWidth <= innerWidth')
    app.get_by_text('查看登录设备',exact=True).click()
    app.locator('.device article strong').filter(has_text='· 本机').wait_for()
    app.get_by_label('同时下载').select_option('3')
    assert app.evaluate("sent.some(m=>m.type==='downloads' && m.action==='parallel' && m.value===3)")
    app.evaluate("""async()=>{
      const reader=(await (await fetch('/api/session')).json()).readerKey;
      const prefix='wackybooks:shelf:'+reader+':';
      localStorage.setItem(prefix+'cleanup',JSON.stringify({days:1}));
      localStorage.setItem(prefix+'book-9',JSON.stringify({favorite:true,tags:['test'],lists:{ReadLater:true},completedEnd:{position:5}}));
    }""")
    app.evaluate("""async () => {
      const {readerKey}=await (await fetch('/api/session')).json();
      window.audioEntries=[
        {id:11,title:'Pending track one',error:'同步失败，等待重试',data:{ReaderKey:readerKey,MutationID:'track-one',Position:12}},
        {id:12,kind:'track',title:'Pending track two',conflict:{Position:8},data:{ReaderKey:readerKey,MutationID:'track-two',ID:12,Position:26,BaseRevision:1,ContentVersion:'track-fixture'}},
        {id:13,title:'Another account',data:{ReaderKey:'other',MutationID:'other',Position:42}}
      ];
      WackyBooksHost.onmessage({data:JSON.stringify({type:'client',audioSnapshot:true,audioPendingList:true})});
    }""")
    first_audio = app.locator(".device article").filter(has_text="Pending track one")
    second_audio = app.locator(".device article").filter(has_text="Pending track two")
    first_audio.get_by_text("同步失败，等待重试",exact=False).wait_for()
    second_audio.get_by_text("本机 00:26 · 服务器 00:08",exact=True).wait_for()
    assert app.get_by_text("Another account").count()==0
    assert not app.evaluate("sent.some(m=>m.type==='retryAudio' && m.id>0)")
    first_audio.get_by_text("重试此项",exact=True).click()
    assert app.evaluate("sent.filter(m=>m.type==='retryAudio' && m.id>0).map(m=>m.id)") == [11]
    app.evaluate("""() => {
      const entry=audioEntries.shift();
      WackyBooksHost.onmessage({data:JSON.stringify({type:'trackSynced',reader:entry.data.ReaderKey,title:entry.title})});
    }""")
    first_audio.wait_for(state="hidden")
    second_audio.wait_for()
    app.get_by_text('最近同步记录',exact=True).click()
    app.locator('.device details p').get_by_text('Pending track one',exact=False).wait_for()
    app.once('dialog',lambda d:d.accept())
    app.get_by_text('备份阅读记录',exact=True).click()
    app.wait_for_function("sent.some(m=>m.type==='exportText')")
    backup=app.evaluate("JSON.parse(sent.find(m=>m.type==='exportText').text)")
    assert len(backup['entries'])==2 and backup['entries'][0][0].endswith(':book-9')
    assert app.evaluate("sent.filter(m=>m.type==='audioSnapshot').some(m=>m.readOnly&&m.settle)")
    assert json.loads(backup['entries'][0][1])['lists']=={'ReadLater':True}
    assert 'completedEnd' not in json.loads(backup['entries'][0][1])
    native_key,native_payload=backup['entries'][1]
    assert native_key.endswith(':native-track-two')
    assert json.loads(native_payload)['data']['Position']==26
    app.evaluate("""()=>WackyBooksHost.onmessage({data:JSON.stringify({type:'client',encryptedBackups:true})})""")
    app.get_by_role('button',name='加密备份阅读记录',exact=True).click()
    app.get_by_label('备份密码',exact=True).fill('a portable backup password')
    app.get_by_label('重复密码',exact=True).fill('wrong confirmation')
    app.get_by_role('button',name='确定',exact=True).click()
    app.get_by_role('alert').get_by_text('请输入两次相同的密码',exact=False).wait_for()
    app.get_by_label('重复密码',exact=True).fill('a portable backup password')
    app.get_by_role('button',name='确定',exact=True).click()
    app.wait_for_function("sent.some(m=>m.name==='WackyBooks-records.encrypted.json')")
    sealed=app.evaluate("JSON.parse(sent.find(m=>m.name==='WackyBooks-records.encrypted.json').text)")
    assert sealed['format']=='wackybooks-records' and sealed['version']==2
    assert backup['reader'] not in json.dumps(sealed) and 'Pending track two' not in json.dumps(sealed)
    fake=dict(backup,entries=[['wackybooks:shelf:'+backup['reader']+':cleanup','{"days":1}']])
    def restore(data):
        app.locator('input[type=file]').set_input_files(dict(name='records.json',mimeType='application/json',buffer=json.dumps(data).encode()))
    restore(fake)
    app.get_by_text('恢复失败',exact=False).first.wait_for()
    app.evaluate('(k)=>localStorage.removeItem(k)',backup['entries'][0][0])
    restore(sealed)
    app.get_by_label('备份密码',exact=True).fill('incorrect password')
    app.get_by_role('button',name='确定',exact=True).click()
    app.get_by_text('密码错误或备份文件已损坏',exact=False).first.wait_for()
    assert app.evaluate('(k)=>localStorage.getItem(k)===null',backup['entries'][0][0])
    bad=dict(sealed,data=('A' if sealed['data'][0]!='A' else 'B')+sealed['data'][1:])
    restore(bad)
    app.get_by_label('备份密码',exact=True).fill('a portable backup password')
    app.get_by_role('button',name='确定',exact=True).click()
    app.get_by_text('密码错误或备份文件已损坏',exact=False).first.wait_for()
    original_progress='**/api/progress?kind=track&id=12'
    upload_progress='**/api/audio/progress?sync=1&id=12'
    app.route(original_progress,lambda r:r.fulfill(json={'Revision':1,'ContentVersion':'track-fixture','Position':8}))
    app.route(upload_progress,lambda r:r.fulfill(json={'Revision':2,'ContentVersion':'track-fixture','Position':26,'MutationID':'track-two'}))
    app.once('dialog',lambda d:d.accept())
    with app.expect_request(lambda r:r.method=='POST' and r.url.endswith('/api/audio/progress?sync=1&id=12')) as upload:
        with app.expect_navigation():
            restore(sealed)
            app.get_by_label('备份密码',exact=True).fill('a portable backup password')
            app.get_by_role('button',name='确定',exact=True).click()
    assert app.evaluate('(k)=>JSON.parse(localStorage.getItem(k)).favorite',backup['entries'][0][0])
    assert upload.value.post_data_json['Position']==26 and upload.value.post_data_json['MutationID']=='track-two'
    app.wait_for_function('k=>localStorage.getItem(k)===null',arg=native_key)
    app.unroute(original_progress)
    app.unroute(upload_progress)
    print('PASS password-protected record backup, corruption and wrong password rejection, and restore of pending native audio')
    # A subscription schedules each new track once, even when refreshed twice.
    app.evaluate("""reader=>localStorage.setItem('wackybooks:subscriptions:'+reader, JSON.stringify({albums:[{name:'Test',library:'1',initialized:true,seen:[1]}]}))""",backup['reader'])
    app.route('**/api/audio?*album=Test*',lambda r:r.fulfill(json={'total':2,'items':[dict(ID=i,Kind='music',Format='mp3',Title='Part '+str(i)) for i in (1,2)]}))
    app.reload()
    app.wait_for_function("sent.some(m=>m.action==='enqueue'&&m.items[0].automatic)")
    app.get_by_text('已订阅专辑',exact=False).first.click()
    with app.expect_response(lambda r:'album=Test' in r.url):app.get_by_text('检查新增曲目').click()
    assert app.evaluate("sent.filter(m=>m.action==='enqueue'&&m.items[0].automatic).map(m=>m.items.map(i=>i.id))")==[[2]]
    app.get_by_text('取消订阅',exact=True).click()
    app.evaluate("""reader=>{
      sessionStorage.periodicAlbums='1';
      localStorage.setItem('wackybooks:subscriptions:'+reader,JSON.stringify({albums:[{name:'Test',library:'1',initialized:true,seen:[1]}]}));
    }""",backup['reader'])
    app.reload()
    app.wait_for_function("sent.some(m=>m.type==='subscriptions'&&m.check&&m.albums[0]?.seen[0]===1)")
    assert not app.evaluate("sent.some(m=>m.action==='enqueue'&&m.items[0].automatic)")
    app.get_by_text('已订阅专辑',exact=False).first.click()
    app.get_by_text('离开应用后也会定期检查',exact=False).wait_for()
    app.get_by_text('取消订阅',exact=True).click()
    assert app.evaluate("sent.filter(m=>m.type==='subscriptions').at(-1).albums.length===0")
    print('PASS Android periodic subscription configuration, old-host fallback and unsubscribe')
    app.goto(base+'/#about')
    app.get_by_text('检查更新',exact=False).first.click()
    assert app.evaluate("sent.some(m=>m.type==='checkUpdate')")
    app.get_by_text('从 GitHub 检查更新',exact=True).click()
    assert app.evaluate("sent.some(m=>m.type==='checkRelease')")
    app.evaluate("""reader=>{
      window.audioEntries=[
        {id:81,title:'Pending A',data:{ReaderKey:reader,MutationID:'a',Position:8}},
        {id:82,title:'Pending B',data:{ReaderKey:reader,MutationID:'b',Position:12}}
      ];
      WackyBooksHost.onmessage({data:JSON.stringify({type:'client',audioSnapshot:true,audioPendingList:true})});
      window.logoutPrompts=[];
      window.confirm=message=>{logoutPrompts.push(message);return logoutPrompts.length===1;};
    }""",backup['reader'])
    def logout():
        app.get_by_label('账户菜单：',exact=False).click()
        app.get_by_role('button',name='退出登录').click()
    app.clock.install()
    logout()
    app.wait_for_function("()=>sent.some(m=>m.type==='finishAudio'&&m.retry)")
    app.clock.fast_forward(13000)
    app.get_by_text('未能确认收听记录已保存',exact=False).first.wait_for()
    assert not app.evaluate("sent.some(m=>m.type==='signout')")
    assert app.request.get(base+'/api/session').json()['authenticated']
    app.evaluate("""()=>{
      logoutPrompts.length=0;
      const send=WackyBooksHost.postMessage;
      WackyBooksHost.postMessage=function(raw){
        send.call(this,raw);
        const m=JSON.parse(raw);
        if(m.type==='finishAudio')queueMicrotask(()=>this.onmessage({data:JSON.stringify({
          type:'audioFinished',reader:m.reader,request:m.request,count:audioEntries.length
        })}));
      };
    }""")
    # The menu remains open after the timed-out attempt.
    if not app.get_by_role('button',name='退出登录').is_visible():
        app.get_by_label('账户菜单：',exact=False).click()
    app.get_by_role('button',name='退出登录').click()
    app.wait_for_function("()=>logoutPrompts.some(m=>m.includes('仍有 2 项记录'))")
    assert not app.evaluate("sent.some(m=>m.type==='signout')")
    assert app.request.get(base+'/api/session').json()['authenticated']
    print('PASS logout remains signed in after missing snapshot and cancelled two-track warning')
    def fake_deleted_slot(route):
        if 'snapshot=1' not in route.request.url:
            return route.continue_()
        response=route.fetch()
        if not response.ok:
            return route.fulfill(response=response)
        snapshot=response.json()
        snapshot['ids'].append(999999)
        route.fulfill(json=snapshot)
    app.route('**/api/audio?**',fake_deleted_slot)
    app.goto(base+'/#music')
    app.get_by_role('button',name='歌曲',exact=True).click()
    app.get_by_role('button',name='播放全部',exact=True).click()
    app.wait_for_function("() => sent.some(m=>m.type==='audio' && m.action==='load' && m.ids?.at(-1)===999999)")
    queued=app.evaluate("sent.findLast(m=>m.type==='audio' && m.action==='load')")
    assert queued['snapshot'] and len(queued['ids'])==2
    app.get_by_role('button',name='播放队列',exact=True).click()
    unavailable=app.get_by_role('button',name='2. 已移除或无权访问')
    unavailable.wait_for()
    assert unavailable.is_disabled()
    app.reload()
    app.get_by_role('button',name='恢复播放队列',exact=False).click()
    app.wait_for_function("() => sent.some(m=>m.type==='audio' && m.action==='load' && m.ids?.at(-1)===999999)")
    restored=app.evaluate("sent.findLast(m=>m.type==='audio' && m.action==='load')")
    assert restored['ids']==queued['ids'] and restored['item']['ID']==queued['item']['ID']
    print('PASS Android online queue snapshot, unavailable slot and resume after page reload')
    app.evaluate("""state=>WackyBooksHost.onmessage({data:JSON.stringify(state)})""", {
        'type':'audioState','reader':restored['reader'],'snapshot':restored['snapshot'],'item':restored['item'],
        'index':restored['index'],'total':restored['total'],'position':4,'duration':90,'playing':False,
        'error':'连接中断，可以重试继续当前曲目','retryAvailable':True,'rate':1,'mode':'order'})
    app.get_by_role('button',name='重试播放',exact=True).click()
    assert app.evaluate("sent.some(m=>m.type==='audio' && m.action==='retry')")
    print('PASS Android retry preserves the current track and queue')
    app.route('**/api/oidc/redeem',lambda route: route.fulfill(status=400,json={'error':'验证码不正确'}))
    app.evaluate("""() => WackyBooksHost.onmessage({data:JSON.stringify({type:'redeem',verifier:'fixture',code:'BADCODE1',challenge:'fixture-challenge'})})""")
    app.wait_for_function("() => sent.some(m=>m.type==='oidcResult' && m.challenge==='fixture-challenge' && m.ok===false)")
    print('PASS app OIDC bridge returns the failed verification result to the originating transaction')
    app.close()

    def progress(fmt):
        return pc.request.get(f"{base}/api/progress?kind=book&id={ids[fmt]}").json()

    # The Android WebView and its online page share a queue of offline changes.
    list_url = base + "/api/list?delta=1"
    assert pc.request.post(list_url, data={"Action": "create", "Name": "稍后阅读"}).ok
    reader_key = pc.request.get(base + "/api/session").json()["readerKey"]
    pending_key = f"wackybooks:offline:{reader_key}:collection-book-{ids['pdf']}"
    pc.evaluate("([key,data])=>localStorage.setItem(key,JSON.stringify(data))", [pending_key, {
        "Collection": True, "ID": ids["pdf"], "Kind": "book", "ReaderKey": reader_key,
        "ContentVersion": "old-file-version",
        "ListMembership": {"稍后阅读": True, "已删除的清单": True},
    }])
    pc.reload()
    pc.goto(base+'/#device')
    pc.get_by_role('button', name='立即同步').click()
    pc.get_by_role('button', name='应用收藏与标签到新版').click()
    pc.wait_for_function("key=>localStorage.getItem(key)===null", arg=pending_key)
    membership = mobile.request.get(f"{base}/api/offline/item?kind=book&id={ids['pdf']}").json()
    assert membership["lists"]=={"稍后阅读": True}
    print("PASS queued custom favorite membership through the online page")

    # Supply the probe result so this test can run without system FFmpeg.
    for page in (pc, mobile):
        page.route(f"**/api/book/{ids['webm']}/video*", lambda route: route.fulfill(
            json={"Video": "vp8", "Duration": 12, "Audio": [], "Subtitles": []}))
    pc.goto(f"{base}/#read/{ids['webm']}")
    pc.wait_for_function("document.querySelector('video')?.readyState>=2")
    pc.locator("video").evaluate("""el=>{
        el.currentTime=7;
        location.hash='#music';
    }""")
    video_progress=wait_for(lambda: progress('webm'), lambda p: p['Position']==7)
    mobile.goto(f"{base}/#read/{ids['webm']}")
    mobile.wait_for_function("""() => {const v=document.querySelector('video');
        return v?.readyState>=2 && !v.seeking && Math.abs(v.currentTime-7)<0.1;}""")
    assert progress('webm')['Revision']==video_progress['Revision']
    print("PASS online video immediate exit and mobile resume")

    def pdf(page):
        page.goto(f"{base}/#read/{ids['pdf']}")
        page.wait_for_function("""() => document.querySelector('iframe')?.contentWindow
            .PDFViewerApplication?.isInitialViewSet""")
        page.wait_for_timeout(400)
        return page.frames[1]

    desktop = pdf(pc)
    desktop.evaluate("PDFViewerApplication.page = 5")
    wait_for(lambda: progress("pdf"), lambda p: p["Position"] == 4)
    desktop.locator('.page[data-page-number="5"] .textLayer span').first.wait_for()
    desktop.locator('.page[data-page-number="5"] .textLayer span').first.evaluate("""el=>{
        const range=document.createRange();range.selectNodeContents(el);
        getSelection().removeAllRanges();getSelection().addRange(range);
    }""")
    pc.get_by_role('button', name='书签、笔记与阅读设置').click()
    pc.get_by_label('高亮颜色').select_option('mint')
    pc.get_by_placeholder('写下想法，留空可保存为书签').fill('Cross-device bookmark')
    pc.get_by_role('button', name='保存笔记').click()
    pc.locator('.marks article').get_by_text('Cross-device bookmark').wait_for()
    pc.locator('.marks article').get_by_text('编辑',exact=True).click()
    pc.get_by_placeholder('写下想法，留空可保存为书签').fill('Updated bookmark')
    pc.get_by_text('保存修改',exact=True).click()
    pc.locator('.marks article').get_by_text('Updated bookmark').wait_for()
    with pc.expect_download() as download:
        pc.get_by_text('导出 Markdown',exact=True).click()
    assert 'Updated bookmark' in download.value.path().read_text()
    pc.get_by_text('进度历史',exact=True).click()
    pc.locator('.marks .results button').first.wait_for()
    pc.locator('.marks header button').click()
    phone = pdf(mobile)
    phone.wait_for_function("() => CSS.highlights.get('wb-mint')?.size===1")
    assert phone.evaluate("() => [...CSS.highlights.get('wb-mint')][0].startContainer.parentElement.closest('.page').dataset.pageNumber")=='5'
    mobile.get_by_role('button', name='书签、笔记与阅读设置').click()
    mobile.locator('.marks article').get_by_text('Updated bookmark').wait_for()
    mobile.locator('.marks article').get_by_text('编辑',exact=True).click()
    mobile.get_by_placeholder('写下想法，留空可保存为书签').fill('Mobile draft')
    pc.get_by_role('button', name='书签、笔记与阅读设置').click()
    pc.locator('.marks article').get_by_text('编辑',exact=True).click()
    pc.get_by_placeholder('写下想法，留空可保存为书签').fill('Desktop revision')
    pc.get_by_text('保存修改',exact=True).click()
    pc.locator('.marks article').get_by_text('Desktop revision').wait_for()
    mobile.get_by_text('保存修改',exact=True).click()
    mobile.get_by_text('服务器 · Desktop revision').wait_for()
    mobile.get_by_text('另存本机副本',exact=True).click()
    mobile.locator('.marks article').get_by_text('Mobile draft').wait_for()
    mobile.locator('.marks article').get_by_text('Desktop revision').wait_for()
    mobile.locator('.marks article').filter(has_text='Desktop revision').get_by_text('编辑',exact=True).click()
    mobile.get_by_placeholder('写下想法，留空可保存为书签').fill('Mobile revision')
    mobile.get_by_text('保存修改',exact=True).click()
    mobile.locator('.marks article').get_by_text('Mobile revision').wait_for()
    pc.locator('.marks article').filter(has_text='Desktop revision').get_by_text('删除',exact=True).click()
    pc.get_by_text('服务器 · Mobile revision').wait_for()
    pc.get_by_text('使用服务器记录',exact=True).click()
    pc.locator('.marks article').get_by_text('Mobile revision').wait_for()
    pc.locator('.marks header button').click()
    print('PASS desktop/mobile concurrent note edit, copy and stale deletion')
    mobile.locator('.marks header button').click()
    assert phone.evaluate("PDFViewerApplication.page") == 5
    phone.evaluate("PDFViewerApplication.page = 8")
    wait_for(lambda: progress("pdf"), lambda p: p["Position"] == 7)
    desktop.evaluate("PDFViewerApplication.page = 3")
    pc.locator(".sync-choice").wait_for()
    assert progress("pdf")["Position"] == 7
    pc.get_by_text("跳到最新").click()
    pc.wait_for_function("""() => document.querySelector('iframe')?.contentWindow
        .PDFViewerApplication?.page === 8""")
    offline_pdf_handoff(browser, base, directory, ids["pdf"],
        pc.request.get(base + "/api/session").json()["readerKey"],
        {**progress("pdf"), "Position": 4, "Revision": 1},
        lambda path, payload: pc.request.post(base + path, data=payload), lambda: progress("pdf"))
    mobile.goto(base + "/#home")
    assert progress("pdf")["Position"]==8
    pdf(mobile).wait_for_function("() => PDFViewerApplication.page === 9")
    pc.goto(f"{base}/#read/{ids['txt']}")
    pc.get_by_text("下一页", exact=True).first.click()
    saved = wait_for(lambda: progress("txt"), lambda p: bool(p["Locator"]))
    assert saved["Locator"]["CFI"].startswith("epubcfi(")
    pc.get_by_role('button',name='书签、笔记与阅读设置').click()
    pc.get_by_placeholder('查找正文').fill('cross-screen')
    pc.get_by_role('button',name='查找',exact=True).click()
    pc.locator('.marks .results button').first.wait_for()
    pc.get_by_text('本批 100 处', exact=True).wait_for()
    pc.get_by_role('button',name='继续搜索').click()
    pc.get_by_text('本批 100 处', exact=True).wait_for()
    pc.locator('.marks header button').click()
    mobile.goto(f"{base}/#read/{ids['txt']}")
    mobile.get_by_text("下一页", exact=True).first.wait_for()
    mobile.wait_for_timeout(600)
    assert progress("txt")["Revision"] == saved["Revision"]
    mobile.context.set_offline(True)
    mobile.get_by_text("下一页", exact=True).first.click()
    mobile.wait_for_function("Object.keys(localStorage).some(k => k.startsWith('wackybooks:progress:'))")
    mobile.context.set_offline(False)
    mobile.evaluate("window.dispatchEvent(new Event('online'))")
    wait_for(lambda: progress("txt"), lambda p: p["Revision"] > saved["Revision"])
    pc.goto(f"{base}/#read/{ids['epub']}")
    pc.get_by_text('下一页',exact=True).first.wait_for()
    pc.get_by_role('button',name='书签、笔记与阅读设置').click()
    pc.get_by_placeholder('查找正文').fill('Chapter two destination')
    pc.get_by_role('button',name='查找',exact=True).click()
    pc.locator('.marks .results button').filter(has_text='Chapter two').click(timeout=8000)
    chapter=wait_for(lambda: progress('epub'),lambda p:p['Position']==1 and p.get('Locator'))
    mobile.goto(f"{base}/#read/{ids['epub']}")
    mobile.wait_for_function("document.querySelector('.reader-pagination input')?.value==='2'")
    mobile.wait_for_timeout(700)
    assert progress('epub')['Revision']==chapter['Revision']
    mobile.goto(base+'/#home')
    pc.goto(base+'/#home')
    result=pc.request.post(base+'/api/reading?sync=1',data={'ID':ids['epub'],'Position':1,
        'Progress':chapter['Progress'],'BaseRevision':chapter['Revision'],'ContentVersion':chapter['ContentVersion'],
        'ReaderKey':reader_key,'Locator':{'V':1,'CFI':'epubcfi(/6/4000!/4/2/1:3)'},'MutationID':'invalid-cfi-test'})
    assert result.ok,result.text()
    mobile.goto(f"{base}/#read/{ids['epub']}")
    mobile.wait_for_function("() => document.querySelector('.reader-pagination input')?.value==='2'")
    mobile.get_by_role('status').filter(has_text='原定位已失效，已按章节或页码恢复').wait_for()
    print('PASS invalid EPUB CFI falls back to the saved chapter')
    pc.goto(f"{base}/#read/{ids['md']}")
    article=pc.locator('article.markdown-reader')
    target=article.get_by_text('Paragraph 040',exact=False)
    target.click()
    target.evaluate("""el=>{const host=el.closest('article');
        host.scrollTop+=el.getBoundingClientRect().top-host.getBoundingClientRect().top+3;}""")
    passage=wait_for(lambda: progress('md'),lambda p: (p.get('Locator') or {}).get('Text'))
    mobile.evaluate("localStorage.setItem('wackybooks-reader-zoom','160')")
    mobile.goto(f"{base}/#read/{ids['md']}")
    mobile_target=mobile.locator('article.markdown-reader').get_by_text('Paragraph 040',exact=False)
    mobile_target.wait_for()
    assert abs(mobile_target.evaluate("""el=>el.getBoundingClientRect().top-
      el.closest('article').getBoundingClientRect().top"""))<90
    assert progress('md')['Revision']==passage['Revision']
    mobile.goto(base+'/#home')
    pc.goto(base+'/#home')
    bad={**passage['Locator'],'Ratio':0.23,'Text':{**passage['Locator']['Text'],'Fingerprint':0}}
    result=pc.request.post(base+'/api/reading?sync=1',data={'ID':ids['md'],'Position':passage['Position'],
        'Progress':passage['Progress'],'BaseRevision':passage['Revision'],'ContentVersion':passage['ContentVersion'],
        'ReaderKey':reader_key,'Locator':bad,'MutationID':'invalid-fingerprint-test'})
    assert result.ok,result.text()
    mobile.goto(f"{base}/#read/{ids['md']}")
    mobile.locator('article.markdown-reader p').first.wait_for()
    mobile.wait_for_function("""() => {const el=document.querySelector('article.markdown-reader');
       return Math.abs(el.scrollTop/(el.scrollHeight-el.clientHeight)-0.23)<0.005;}""")
    print('PASS desktop to phone Markdown paragraph resume and invalid locator ratio fallback')
    chunk_url = f"{base}/api/book/{ids['chunk']}/file?preview=1&page=1&encoding="
    chunk_requests = []
    def observe_chunk(route):
        chunk_requests.append(route.request.url)
        if len(chunk_requests)>1:
            route.abort()
        else:
            route.continue_()
    pc.route(chunk_url+'*',observe_chunk)
    pc.goto(f"{base}/#read/{ids['chunk']}")
    pc.locator('.config-reader pre').wait_for()
    pc.get_by_role('button',name='书签、笔记与阅读设置').click()
    setting=pc.get_by_label('预取下一章')
    assert not setting.is_checked() and not chunk_requests
    with pc.expect_response(lambda r:r.url.startswith(chunk_url)) as speculative:
        setting.check()
    assert speculative.value.ok and speculative.value.body()
    pc.locator('dialog button').filter(has_text='关闭').first.click()
    pc.get_by_text('下一页',exact=True).first.click()
    wait_for(lambda: progress('chunk'),lambda p:p['Position']==1)
    assert len(chunk_requests)==1,chunk_requests
    pc.unroute(chunk_url+'*',observe_chunk)
    print('PASS opt-in TXT next section prefetch is reused without another preview request')
    pc.locator('.config-reader pre').evaluate("el=>el.parentElement.scrollTop=1800")
    chunk=wait_for(lambda: progress('chunk'),lambda p: p['Position']==1 and (p.get('Locator') or {}).get('Text'))
    pc.get_by_label('文本编码').select_option('GB18030')
    pc.wait_for_function("() => document.querySelector('.config-reader')?.scrollTop > 1650")
    mobile.goto(f"{base}/#read/{ids['chunk']}")
    mobile.locator('.config-reader pre').wait_for()
    mobile.wait_for_function("() => document.querySelector('.config-reader')?.scrollTop > 1650")
    assert progress('chunk')['Revision']==chunk['Revision']
    print('PASS chunked TXT restores a saved text location after encoding switch and on mobile')
    mobile.close()
    pc.goto(base + "/#music")
    pc.get_by_text("music", exact=True).first.click()
    pc.wait_for_function("document.querySelector('audio').currentTime > 0.5")
    pc.locator('button[aria-label="暂停"]').click()
    sound = wait_for(lambda: pc.request.get(base + "/api/progress?kind=track&id=1").json(),
                     lambda p: p["Position"] > 0)
    assert sound["Duration"] == 90
    pc.locator('button[aria-label="播放队列"]').click()
    pc.get_by_text('收听历史',exact=True).click()
    pc.locator('.queue-row button').first.click()
    assert not errors, errors
    assert pc.locator(".sync-choice").count() == 0
    assert [v["Position"] for v in rejected if not v.get("Heartbeat")] == [2], rejected
    print("Rejected stale heartbeats", sum(bool(v.get("Heartbeat")) for v in rejected))
    pc.goto(f"{base}/#read/{ids['pdf']}")
    pdf(pc)
    pc.get_by_role('button',name='书签、笔记与阅读设置').click()
    pc.get_by_placeholder('查找正文').fill('WackyBooks Page 12')
    pc.get_by_role('button',name='查找',exact=True).click()
    pc.frame_locator('iframe[title="PDF 阅读器"]').locator('#findInput').wait_for()
    assert pc.frame_locator('iframe[title="PDF 阅读器"]').locator('#findInput').input_value()=='WackyBooks Page 12'

    pc.get_by_role('button',name='书签、笔记与阅读设置').click()
    pc.get_by_label('PDF 显示方式').select_option('page-fit')
    pc.get_by_label('阅读区亮度').evaluate("""el=>{el.value=55;el.dispatchEvent(new Event('change',{bubbles:true}));}""")
    pc.locator('.marks header button').click()
    assert pc.locator('.pdf-reader-frame').evaluate("el=>getComputedStyle(el).filter")=='brightness(0.55)'
    pc.reload()
    pc.wait_for_function("""()=>document.querySelector('.pdf-reader-frame iframe')?.contentWindow
        .PDFViewerApplication?.pdfViewer?.currentScaleValue==='page-fit'""")
    assert pc.locator('.pdf-reader-frame').evaluate("el=>getComputedStyle(el).filter")=='brightness(0.55)'

    pdf_frame=pc.frames[1]
    pc.get_by_role('button',name='书签、笔记与阅读设置').click()
    pc.get_by_label('翻页手势').select_option('custom')
    pc.get_by_label('点击区宽度').select_option('30')
    pc.get_by_label('左侧动作').select_option('previous')
    pc.locator('.marks header button').click()
    pdf_frame.evaluate("PDFViewerApplication.page=8")
    pdf_frame.locator('#viewerContainer').evaluate("""el=>{
      const r=el.getBoundingClientRect();
      const point=new Touch({identifier:1,target:el,clientX:r.left+r.width*.27,clientY:r.top+30});
      el.dispatchEvent(new TouchEvent('touchstart',{bubbles:true,touches:[point]}));
      el.dispatchEvent(new TouchEvent('touchend',{bubbles:true,changedTouches:[point]}));
    }""")
    pdf_frame.wait_for_function("() => PDFViewerApplication.page===7")
    print('PASS configurable click zones in the PDF reader')

    # Exercise the real all-book screen and a second signed-in browser.
    url=base+f"/api/annotations?id={ids['pdf']}"
    version=progress("pdf")["ContentVersion"]
    for i in range(32):
        note=dict(UID=f"library-note-{i:02d}",Note=f"Index fixture {i:02d}",Position=3,
                  ContentVersion=version,ReaderKey=reader_key,MutationID=secrets.token_hex(12))
        assert pc.request.post(url,data=note).ok
    other=client(390)
    for page in (pc,other):
        page.goto(base+"/#device")
        page.get_by_text('全库书签与笔记',exact=True).click()
        library=page.locator('details').filter(has=page.locator('summary',has_text='全库书签与笔记'))
        library.get_by_placeholder('搜索书名、笔记或摘录').fill('Index fixture')
        library.get_by_role('button',name='搜索',exact=True).click()
        library.get_by_role('button',name='加载更多').wait_for()
        assert library.locator('article').count()==30
    library=pc.locator('details').filter(has=pc.locator('summary',has_text='全库书签与笔记'))
    with pc.expect_download() as download:
        library.get_by_role('link',name='导出全部匹配结果（Markdown）').click()
    contents=download.value.path().read_text()
    assert contents.count('Index fixture')==32 and 'Updated bookmark' not in contents
    library.get_by_role('button',name='加载更多').click()
    library.get_by_role('button',name='加载更多').wait_for(state='detached')
    assert library.locator('article').count()==32
    row=library.locator('article').filter(has_text='Index fixture 31')
    row.get_by_role('button',name='编辑',exact=True).click()
    library.get_by_label('编辑笔记').fill('Index fixture desktop draft')
    remote=other.locator('details article').filter(has_text='Index fixture 31')
    remote.get_by_role('button',name='编辑',exact=True).click()
    other.get_by_label('编辑笔记').fill('Index fixture mobile edit')
    other.get_by_role('button',name='保存修改').click()
    other.get_by_text('Index fixture mobile edit',exact=True).wait_for()
    library.get_by_role('button',name='保存修改').click()
    pc.get_by_text('服务器版本 · Index fixture mobile edit',exact=True).wait_for()
    pc.get_by_role('button',name='另存副本').click()
    copy=library.locator('article').filter(has_text='Index fixture desktop draft')
    copy.get_by_text('Index fixture desktop draft',exact=True).wait_for()
    pc.once('dialog',lambda d:d.accept())
    copy.get_by_role('button',name='删除',exact=True).click()
    copy.wait_for(state='detached')
    library.locator('article').filter(has_text='Index fixture mobile edit').get_by_role('button',name='位置 4').click()
    pc.wait_for_function("""() => document.querySelector('iframe')?.contentWindow
        .PDFViewerApplication?.page===4""")
    other.close()
    assert not errors,errors
    print('PASS annotation library search, pagination, complete export, concurrent edit, deletion and reader jump')

    print("PASS desktop/mobile PDF conflict, Android offline PDF handoff, EPUB cross-chapter search and resume, TXT CFI, offline retry, audio progress and pending list, subscription deduplication")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as temp, sync_playwright() as playwright:
        root = Path(temp)
        media = root / "books"
        media.mkdir()
        binary = root / "wackybooks"
        subprocess.run(["go", "build", "-o", binary, "./cmd/wackybooks"], check=True)
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            addr = f"127.0.0.1:{sock.getsockname()[1]}"
        env = dict(os.environ, WACKY_ADDR=addr, WACKY_DATA=str(root / "data"), WACKY_PROGRESS_SYNC="1")
        server = subprocess.Popen([binary], env=env)
        try:
            with playwright.chromium.launch() as browser:
                exercise(browser, "http://" + addr, media)
        finally:
            server.terminate()
            server.wait(timeout=10)
