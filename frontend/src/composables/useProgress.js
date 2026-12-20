import { android, client, listen, send } from '../platform/index.js';
import { onUnmounted, shallowRef, watch } from 'vue';

const uuid = () => Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join('');
const prefix = reader => 'wackybooks:progress:' + reader + ':';
function storedKeys(reader) {
  try { return Object.keys(localStorage).filter(k => k.startsWith(prefix(reader))); }
  catch { return []; }
}
function store(key, data) {
  try {
    if (data) localStorage.setItem(key, JSON.stringify(data));
    else localStorage.removeItem(key);
  } catch { /* Private browsing may only allow the in-memory queue. */ }
}

// One in-flight request and one coalesced snapshot per visit. A different tab
// never inherits a revision just because another tab confirmed its write.
export function useProgress({ api, identity, signed, notice, catalog, onLogout }) {
  const conflicts = shallowRef([]);
  const lastSync = shallowRef(0), syncing = shallowRef(false), nativePending = shallowRef(false);
  const device = android ? 'Android 安装版' : /Mobile|Android/i.test(navigator.userAgent) ? '手机浏览器' : '电脑浏览器';
  const extras = reader => 'wackybooks:offline:' + reader + ':';
  function extraKeys(reader) {
    try { return Object.keys(localStorage).filter(k => k.startsWith(extras(reader))); } catch { return []; }
  }
  const failures = new Map(), extraErrors = new Map(), sendingExtras = new Set();
  function audioSnapshot(readOnly = false, settle = false) {
    const reader = identity.value?.readerKey;
    if (!client.audioSnapshot || !reader) return Promise.resolve([]);
    const request = uuid();
    return new Promise((resolve, reject) => {
      function receive({detail}) {
        if (detail.request !== request || detail.reader !== reader) return;
        clearTimeout(timeout);
        window.removeEventListener('wb:audioSnapshot', receive);
        if (identity.value?.readerKey !== reader) return reject(Error('账号已切换'));
        resolve(detail.entries);
      }
      const timeout = setTimeout(() => {
        window.removeEventListener('wb:audioSnapshot', receive);
        reject(Error('未能确认原生收听记录，请稍后重试'));
      }, 12000);
      window.addEventListener('wb:audioSnapshot', receive);
      send('audioSnapshot', {reader, request, readOnly, settle});
    });
  }
  let nativeRows = [], readingNative = false;
  async function refreshNative() {
    const owner = identity.value;
    if (!signed.value || !client.audioPendingList || !owner || readingNative) return;
    readingNative = true;
    try {
      const entries = await audioSnapshot(true);
      if (owner === identity.value && signed.value) {
        nativeRows = entries.filter(row => row.data?.ReaderKey === owner.readerKey && Number.isSafeInteger(row.id));
      }
    } finally { readingNative = false; }
  }
  function pendingItems() {
    const reader = identity.value?.readerKey;
    if (!reader) return [];
    const rows = [];
    for (const key of [...storedKeys(reader), ...extraKeys(reader)]) {
      try {
        const item = JSON.parse(localStorage.getItem(key)), data = item.data || item;
        const type = data.Visit ? '阅读时长' : data.UID ? '书签与笔记' : data.Collection ? '收藏与标签' : item.kind === 'track' ? '收听进度' : '阅读与观看进度';
        const visit = [...visits].find(v => v.key === key);
        const issue = extraErrors.get(key);
        rows.push({ key, type, title: item.title || item.Title || '#' + (item.id || data.ID),
          visit:visit?.remote ? visit : null, issue:issue?.raw === localStorage.getItem(key) ? issue : null,
          error: visit?.remote ? '等待选择进度' : failures.get(key) });
      } catch { rows.push({ key, title: '本机记录', error: '无法读取，请先备份' }); }
    }
    if (client.audioPendingList) {
      const webMutations = new Set(storedKeys(reader).map(key => key.slice(prefix(reader).length)));
      for (const row of nativeRows) {
        if (row.data.ReaderKey !== reader || webMutations.has('native-' + row.data.MutationID)) continue;
        rows.push({key:'audio-' + row.id, type:'收听进度', title:row.title || '#' + row.id,
          audioConflict:row.conflict, position:row.data.Position, error:row.conflict ? '等待选择进度' : row.error});
      }
    } else if (nativePending.value) rows.push({key:'native', type:'收听进度', title:nativeTitle || '当前播放'});
    return rows;
  }
  async function retryItem(key) {
    const owner = identity.value;
    if (!owner || !signed.value) return;
    if (/^audio-\d+$/.test(key) && client.audioPendingList) {
      send('retryAudio', {reader:owner.readerKey, id:Number(key.slice(6))});
      return;
    }
    if (key === 'native') return send('audio',{action:'flush',reader:owner.readerKey});
    if (key.startsWith(extras(owner.readerKey))) return syncExtras(owner,[key]);
    if (!key.startsWith(prefix(owner.readerKey))) return;
    const visit = [...visits].find(v => v.key === key);
    if (visit) return refresh(visit);
    await restore(owner,[key]);
  }
  function pendingCount(nativeCount = Number(nativePending.value)) {
    const key = identity.value?.readerKey;
    return key ? storedKeys(key).length + extraKeys(key).length + nativeCount : 0;
  }
  async function prepareLogout() {
    if(pendingCount())await manual();
    const owner=identity.value;
    if(!android || !client.audioSnapshot || !owner?.readerKey)return pendingCount();
    const request=uuid();
    const count=await new Promise((resolve,reject)=>{
      const finish=({detail})=>{
        if(detail.request && detail.request!==request || detail.reader && detail.reader!==owner.readerKey ||
          !Number.isSafeInteger(detail.count) || detail.count<0)return;
        clearTimeout(timer);
        window.removeEventListener('wb:audioFinished',finish);
        resolve(detail.count);
      };
      const timer=setTimeout(()=>{
        window.removeEventListener('wb:audioFinished',finish);
        reject(Error('未能确认收听记录已保存。当前仍保持登录，可稍后重试。'));
      },12000);
      window.addEventListener('wb:audioFinished',finish);
      send('finishAudio',{reader:owner.readerKey,request,retry:true});
    });
    if(owner!==identity.value)throw Error('账号已切换，请重新确认退出。');
    // The host counts native records independently of the web queue.
    const native=client.audioPendingList ? await audioSnapshot(true) : null;
    if(owner!==identity.value)throw Error('账号已切换，请重新确认退出。');
    if(!native || !Array.isArray(native))return pendingCount(count);
    const webKeys=new Set(storedKeys(owner.readerKey));
    const outstanding=native.filter(row=>row.data?.ReaderKey===owner.readerKey && !webKeys.has(prefix(owner.readerKey)+'native-'+row.data.MutationID));
    return pendingCount(outstanding.length);
  }
  let nativeId, nativeTitle;
  listen('audioState', e => { if(e.reader===identity.value?.readerKey){nativeId=e.item?.ID;nativeTitle=e.item?.Title;nativePending.value = !!e.pending;} });
  listen('audioClosed', e=>{if(e.reader===identity.value?.readerKey && e.id===nativeId)nativePending.value=false;});
  listen('logout',()=>{nativePending.value=false;});
  const recent = shallowRef([]);
  function synced(owner, label) {
    if (owner !== identity.value) return;
    lastSync.value = Date.now();
    if (label) {
      recent.value = [{ label, time:lastSync.value }, ...recent.value].slice(0,20);
      store('wackybooks:log:'+owner.readerKey,recent.value);
    }
    store('wackybooks:synced:' + owner.readerKey, lastSync.value);
  }
  listen('trackSynced', row => {
    const owner = identity.value;
    if (owner && row.reader === owner.readerKey) synced(owner, row.title || '收听进度');
  });
  function updateMark(owner, data, mark) {
    const shelfKey = 'wackybooks:shelf:'+owner.readerKey+':book-'+data.ID;
    const state = JSON.parse(localStorage.getItem(shelfKey)||'{}');
    state.marks = (state.marks || []).filter(m => m.UID !== data.UID);
    if (mark?.UID && !mark.Delete) state.marks.unshift({...mark,ID:data.ID});
    store(shelfKey,state);
  }
  function updateCollection(owner, data, remote) {
    const key='wackybooks:shelf:'+owner.readerKey+':'+data.Kind+'-'+data.ID;
    const state=JSON.parse(localStorage.getItem(key)||'{}');
    if(remote.missingList && state.lists)delete state.lists[remote.missingList];
    if(typeof remote.favorite==='boolean')state.favorite=remote.favorite;
    if(Array.isArray(remote.tags))state.tags=remote.tags;
    if(remote.lists)state.lists=remote.lists;
    store(key,state);
  }
  async function resolveExtra(key, issue, copy) {
    const owner=identity.value;
    if(!owner || !signed.value || !key.startsWith(extras(owner.readerKey)) || sendingExtras.has(key) ||
       extraErrors.get(key)!==issue || localStorage.getItem(key)!==issue.raw)return;
    const data=JSON.parse(issue.raw);
    if(copy==='collection'){
      if(!data.Collection || !issue.collectionVersion)return;
      store(key,{...data,ContentVersion:issue.collectionVersion});
      if(localStorage.getItem(key)===issue.raw)return;
      failures.delete(key);extraErrors.delete(key);
      await syncExtras(owner,[key]);
      return;
    }
    if(copy){
      if(!data.UID || data.Delete || !issue.current)return;
      const note={...data,UID:uuid(),Revision:0,MutationID:uuid()};
      const next=extras(owner.readerKey)+'note-'+note.UID;
      store(next,note);
      if(!localStorage.getItem(next)){notice.value='空间不足，原记录已保留';return;}
      updateMark(owner,note,note);
    }else if(!confirm('放弃这条未同步的修改？此操作不能撤销。'))return;
    if(data.UID)updateMark(owner,data,issue.current);
    if(data.Collection){
      try{
        const remote=await (await api('/api/offline/item?kind='+data.Kind+'&id='+data.ID)).json();
        if(owner!==identity.value || localStorage.getItem(key)!==issue.raw)return;
        updateCollection(owner,data,remote);
      }catch(e){if(![403,404].includes(e.status)){notice.value=e.message;return;}}
    }
    if(owner!==identity.value || localStorage.getItem(key)!==issue.raw)return;
    store(key,null);failures.delete(key);extraErrors.delete(key);
    if(copy)await syncExtras(owner);
  }
  async function syncExtras(owner, keys = extraKeys(owner.readerKey)) {
    if (!owner?.readerExtras) return;
    for (const key of keys) {
      if (owner !== identity.value || !signed.value) break;
      if(sendingExtras.has(key))continue;
      sendingExtras.add(key);
      let raw;
      try {
        raw = localStorage.getItem(key);
        if(!raw)continue;
        const data = JSON.parse(raw);
        if (data.ReaderKey !== owner.readerKey || !Number.isSafeInteger(data.ID) || data.Collection && !['track','book'].includes(data.Kind)) continue;
        const url = data.Collection ? '/api/offline/item?kind='+data.Kind+'&id='+data.ID : data.Visit ? '/api/offline/time' : '/api/annotations?id=' + data.ID;
        if (data.ListMembership && Object.keys(data.ListMembership).length && !owner.offlineLists) {
          failures.set(key,'当前服务不支持同步自定义收藏清单');
          continue;
        }
        const result = await (await api(url,'POST',data)).json();
        if (owner !== identity.value) return;
        if (raw === localStorage.getItem(key)) {
          if(result.mark)updateMark(owner,data,data.Delete ? null : result.mark);
          if(data.Collection)updateCollection(owner,data,result);
        }
        failures.delete(key);extraErrors.delete(key);
        if (raw === localStorage.getItem(key)) store(key, null);
        synced(owner, (data.Title || "#"+data.ID)+" · 离线记录");
      } catch (e) {
        if(owner!==identity.value) return;
        failures.set(key,e.message);
        if([400,403,404,409].includes(e.status) && raw===localStorage.getItem(key)){
          const data=JSON.parse(raw);
          if(e.missingList && Object.hasOwn(data.ListMembership||{},e.missingList)){
            delete data.ListMembership[e.missingList];
            updateCollection(owner,data,e);
            const pending=Object.keys(data.ListMembership).length||data.Favorite!=null||data.Add?.length||data.Remove?.length;
            store(key,pending?data:null);
            failures.delete(key);extraErrors.delete(key);
            notice.value='收藏清单已删除：'+e.missingList;
            if(pending)queueMicrotask(()=>void syncExtras(owner,[key]));
            continue;
          }
          extraErrors.set(key,{raw,current:e.current,local:data.Note||data.Quote,canCopy:!!(data.UID && !data.Delete && e.current && !e.version),
            collectionVersion:data.Collection && e.version!==data.ContentVersion ? e.version : undefined});
          notice.value='有离线记录需要处理，请打开「下载与同步」';
        } else notice.value='离线记录待同步';
      } finally { sendingExtras.delete(key); }
    }
  }
  async function manual() {
    if (!signed.value || syncing.value || !supported()) return;
    syncing.value = true;
    try {
      const owner = identity.value;
      if (client.audioPendingList) send('retryAudio', {reader:owner.readerKey, id:0});
      else send('audio', {action:'flush', reader:owner.readerKey});
      await restoring;
      await Promise.all([...visits].map(v => v.pending || refresh(v)));
      await restore(owner);
      await syncExtras(owner);
    } finally { syncing.value = false; }
  }
  function clear(keepLocal = false) {
    const key = identity.value?.readerKey;
    for (const name of [...storedKeys(key), ...extraKeys(key)]) store(name, null);
    try { for (const name of Object.keys(localStorage)) if (name.startsWith('wackybooks:shelf:' + key + ':') && !(keepLocal && name.startsWith('wackybooks:shelf:' + key + ':local-'))) store(name, null); } catch {}
    store('wackybooks:subscriptions:'+key,null);
    store('wackybooks:synced:' + key, null);
    store('wackybooks:log:'+key,null);recent.value=[];failures.clear();
    lastSync.value = 0;
  }
  const visits = new Set();
  const active = v => signed.value && v.owner === identity.value;
  const supported = () => identity.value?.progressProtocol === 1;
  const current = (kind, id) => api('/api/progress?kind=' + kind + '&id=' + id).then(r => r.json());
  function confirmed(v, record) {
    v.record = record;
    failures.delete(v.key);
    synced(v.owner, v.sending?.Heartbeat ? '' : v.title);
    send('confirmed', { title:v.title, reader: v.owner.readerKey, key: v.kind + '-' + v.id, record });
    if (v.kind === 'book') catalog.value.reading[v.id] = record;
  }
  function remember(v) {
    const data = v.next && !v.next.Heartbeat ? v.next : v.sending;
    store(v.key, data && !data.Heartbeat ? {
      kind: v.kind, id: v.id, title: v.title, data, parent: v.sending?.MutationID,
    } : null);
  }
  function conflict(v, latest) {
    v.remote = latest;
    if (!conflicts.value.includes(v)) conflicts.value = [...conflicts.value, v];
  }
  function remove(v) {
    visits.delete(v);
    conflicts.value = conflicts.value.filter(item => item !== v);
    store(v.key, null);
  }
  async function drain(v) {
    if (v.pending || v.remote || !active(v) || v.record.Revision < 0) return v.pending;
    v.pending = (async () => {
      while (v.next && active(v) && !v.remote) {
        const body = v.sending = v.next;
        v.next = null;
        remember(v);
        try {
          const url = v.kind === 'book' ? '/api/reading?sync=1' : '/api/audio/progress?sync=1&id=' + v.id;
          const p = await (await api(url, 'POST', body, true)).json();
          if (!active(v)) return;
          confirmed(v, p);
          if (v.next) v.next.BaseRevision = p.Revision;
          v.sending = null;
          remember(v);
        } catch (e) {
          if (!active(v)) return;
          if ([400,403,404].includes(e.status)) {
            remove(v);
            v.disabled = true;
            notice.value = e.message;
            break;
          }
          failures.set(v.key,e.message);
          if (body.Heartbeat && !v.next && v.closed) break;
          if (!v.next || v.next.Heartbeat) v.next = body;
          if (e.status === 409 && e.current) conflict(v, e.current);
          else notice.value = '进度待同步，联网后将重试';
          remember(v);
          break;
        }
      }
      if (v.closed && !v.next && !v.remote) remove(v);
    })().finally(() => { v.pending = null; });
    return v.pending;
  }
  function save(v, data) {
    if (!v || !active(v) || v.disabled) return;
    if (data.Heartbeat && (v.next || v.remote || v.sending)) return v.pending;
    v.next = {
      ID: v.id, Device: device, ReaderKey: v.owner.readerKey, BaseRevision: v.record.Revision,
      ContentVersion: v.record.ContentVersion, MutationID: uuid(), ...data,
      ElapsedMS: Math.min(30000, (data.ElapsedMS || 0) + (v.next?.ElapsedMS || 0)),
    };
    remember(v);
    return drain(v);
  }
  async function open(kind, item, reload) {
    if (!supported()) return null;
    const owner = identity.value;
    await restoring;
    let record;
    try { record = await current(kind, item.ID); }
    catch (e) {
      if ((e.status && e.status < 500) || owner !== identity.value) throw e;
      notice.value = '未能获取最新进度，暂用本机记录。联网后将核对位置。';
      const cached = kind === 'book' ? catalog.value.reading[item.ID] : item;
      // Never send a blind legacy write or assume a revision from a list.
      record = { Position: cached?.Position || 0, Progress: cached?.Progress, Duration: cached?.Duration,
        Revision: -1, ContentVersion: '' };
    }
    if (owner !== identity.value) throw new Error('账号已切换');
    if (record.Changed) notice.value = '文件已更新，已回退到原有位置';
    const v = { kind, id: item.ID, title: item.DisplayName || item.Title, owner, record, reload,
      key: prefix(owner.readerKey) + uuid() };
    visits.add(v);
    return v;
  }
  function close(v) {
    if (!v) return;
    if (v.next?.Heartbeat) { v.next = null; remove(v); }
    v.closed = true;
    if (!v.next && !v.pending && !v.remote) remove(v);
  }
  const versionChanged = v => !!v?.next?.ContentVersion && v.next.ContentVersion !== v.remote?.ContentVersion;
  function oldPosition(v) {
    const { Position, Progress } = v.next;
    if (v.kind === 'track') return Math.floor(Position / 60) + ':' + String(Math.floor(Position % 60)).padStart(2,'0');
    return Progress != null ? Progress + '%' : '位置 ' + (Position + 1);
  }
  async function reviewVersion(v) {
    if (!active(v) || !versionChanged(v)) return;
    const previous = oldPosition(v);
    await resolve(v, false);
    notice.value = '旧版停在 ' + previous + '。请在新版中重新定位。';
  }
  async function resolve(v, keep) {
    if (!active(v) || !v.remote || (keep && versionChanged(v))) return;
    const latest = v.remote;
    v.remote = null;
    conflicts.value = conflicts.value.filter(x => x !== v);
    confirmed(v, latest);
    if (keep && v.next && (!v.next.ContentVersion || latest.ContentVersion === v.next.ContentVersion)) {
      const data = v.next.Heartbeat ? { ...v.next, Heartbeat: false } : v.next;
      v.next = null;
      if (data) {
        const { BaseRevision, MutationID, ContentVersion, ...rest } = data;
        await save(v, { ...rest, ElapsedMS: 0 });
      }
    } else {
      v.disabled = true;
      remove(v);
      if (!v.closed) v.reload?.();
    }
  }
  async function refresh(v) {
    if (v.disabled || v.remote || v.pending || !active(v)) return;
    try {
      const latest = await current(v.kind, v.id);
      if (!active(v) || v.pending || v.disabled || !visits.has(v)) return;
      if (v.next && v.next.MutationID === latest.MutationID) {
        confirmed(v, latest);
        v.next = null;
        remember(v);
        if (v.closed) remove(v);
      } else if (latest.Revision !== v.record.Revision || latest.ContentVersion !== v.record.ContentVersion) {
        if (!v.next && !v.closed && !v.snapshot) return;
        if (!v.next) saveSnapshot(v);
        conflict(v, latest);
      } else if (v.next) await drain(v);
    } catch (e) {
      failures.set(v.key,e.message);
      if ([403,404].includes(e.status)) { v.disabled = true; remove(v); }
    }
  }
  function saveSnapshot(v) {
    const data = v.snapshot?.();
    if (data) v.next = { ...data, ContentVersion: v.record.ContentVersion };
  }
  listen('pendingAudio', entry => {
    const owner = identity.value;
    if (!supported() || !signed.value || entry.data?.ReaderKey !== owner.readerKey) return;
    const key = prefix(owner.readerKey) + 'native-' + entry.data.MutationID;
    store(key, entry);
    try {
      if (!localStorage.getItem(key)) return;
      send('pendingStored', { id: entry.id, mutation: entry.data.MutationID });
      if (![...visits].some(v => v.key === key)) void restore(owner, [key]);
    } catch { /* Android retains the record if WebView storage is unavailable. */ }
  });
  async function restore(owner, keys = storedKeys(owner.readerKey)) {
    for (const key of keys) {
      if (owner !== identity.value) return;
      try {
        const { kind, id, data, title, parent } = JSON.parse(localStorage.getItem(key));
        if (!['book','track'].includes(kind) || data.ReaderKey !== owner.readerKey || data.Heartbeat || !Number.isSafeInteger(id)) continue;
        if ([...visits].some(v=>v.key===key)) continue;
        const v = { key, owner, kind, id, title, next: data, closed: true,
          record: { Revision: data.BaseRevision, ContentVersion: data.ContentVersion } };
        visits.add(v);
        if (parent && parent !== data.MutationID) {
          const latest = await current(kind, id);
          if (latest.MutationID === parent) v.record.Revision = data.BaseRevision = latest.Revision;
        }
        await refresh(v);
      } catch { /* A stale or inaccessible entry will never be sent across accounts. */ }
    }
  }
  function resume() {
    if (document.hidden || !signed.value) return;
    void manual();
  }
  let restoring;
  watch(signed, yes => {
    if (yes && supported()) {
      try { lastSync.value = Number(localStorage.getItem('wackybooks:synced:' + identity.value.readerKey)) || 0; } catch {}
      try { recent.value=JSON.parse(localStorage.getItem('wackybooks:log:'+identity.value.readerKey)||'[]'); } catch { recent.value=[]; }
      restoring = restore(identity.value);
      void syncExtras(identity.value);
    }
    if (!yes) { nativeRows = []; failures.clear();extraErrors.clear();recent.value=[];visits.clear(); conflicts.value = []; nativePending.value = false; lastSync.value = 0; }
  });
  onLogout(async () => {
    await Promise.all([...visits].map(v => v.pending));
  });
  const retry = setInterval(() => {
    if (!document.hidden) for (const v of visits) if (v.next || v.record.Revision < 0) void refresh(v);
  }, 15000);
  onUnmounted(() => clearInterval(retry));
  const events = [[window,'online'],[window,'pageshow'],[document,'visibilitychange']];
  events.forEach(([target, event]) => target.addEventListener(event, resume));
  onUnmounted(() => events.forEach(([target, event]) => target.removeEventListener(event, resume)));
  return { lastSync, syncing, audioSnapshot, refreshNative, resolveExtra, pendingItems, retryItem, recent, prepareLogout, manual, clear, device, conflicts, resolve, versionChanged, oldPosition, reviewVersion, open, close, save, supported };
}
