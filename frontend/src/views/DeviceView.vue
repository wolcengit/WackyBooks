<script setup>
import { clock } from '../composables/useAudio.js';
import AnnotationLibrary from '../components/AnnotationLibrary.vue';
import { exportRecord, recordKey, validRecord } from '../lib/readerBackup.js';
import { canEncryptRecords, decryptRecords, encryptRecords, encryptedRecordLimit, encryptedRecords, recordLimit } from '../lib/backupEncryption.js';
import { saveText } from '../lib/readingTools.js';
import { onUnmounted, ref, shallowRef } from 'vue';
import { client, listen, send } from '../platform/index.js';
import { useAppContext } from '../context.js';
const { subscriptions, session: { sync, identity, api, notice } } = useAppContext();
const devices=ref([]),restoreFile=ref(null);
async function listDevices(id){
  if(id && !confirm('注销这台设备的在线会话？'))return;
  try {devices.value=await (await api('/api/devices',id?'POST':'GET',id?{ID:id}:undefined)).json();}
  catch(e){notice.value=e.message;}
}
const passwordDialog=ref(null),password=ref(''),repeatPassword=ref(''),passwordMode=ref(''),passwordError=ref('');
let passwordResult;
function requestBackupPassword(mode){
  passwordMode.value=mode;password.value='';repeatPassword.value='';passwordError.value='';
  return new Promise(resolve=>{
    passwordResult=resolve;
    passwordDialog.value.showModal();
  });
}
function acceptBackupPassword(){
  if(password.value.length<1 || password.value.length>128 ||
      passwordMode.value==='export' && (password.value.length<10 || password.value!==repeatPassword.value)){
    passwordError.value=passwordMode.value==='export'?'请输入两次相同的密码，至少 10 个字符。':'请输入密码。';
    return;
  }
  passwordDialog.value.close('accepted');
}
function closeBackupPassword(){
  const result=passwordDialog.value.returnValue==='accepted'?password.value:null;
  passwordDialog.value.returnValue='';
  password.value='';repeatPassword.value='';passwordError.value='';
  passwordResult?.(result);passwordResult=undefined;
}
onUnmounted(()=>passwordResult?.(null));

async function backup(encrypted=false){
  const owner=identity.value;
  if(!encrypted&&!confirm('备份包含阅读位置、笔记、标签和待同步记录，不包含文档原件。请保存在安全位置。'))return;
  const data={version:1,origin:location.origin,reader:owner.readerKey,entries:[]};
  try {
    for(const k of Object.keys(localStorage))if(recordKey(k,data.reader))
      data.entries.push([k,exportRecord(k,localStorage.getItem(k),data.reader)]);
    const seen=new Set(data.entries.map(([key])=>key));
    for(const {kind,id,title,parent,data:body} of await sync.audioSnapshot(true,true)){
      if(body?.ReaderKey!==data.reader)continue;
      const key='wackybooks:progress:'+data.reader+':native-'+body.MutationID;
      const entry={kind,id,title,parent,data:body};
      if(!validRecord(key,entry,data.reader))throw Error('无法备份收听记录，请先同步');
      if(!seen.has(key)){seen.add(key);data.entries.push([key,JSON.stringify(entry)]);}
    }
    if(owner!==identity.value)return;
    let json=JSON.stringify(data);
    if(new Blob([json]).size>recordLimit)throw Error('记录超过 5 MB，请先同步并按书导出笔记');
    if(encrypted){
      const secret=await requestBackupPassword('export');
      if(!secret || owner!==identity.value)return;
      json=JSON.stringify(await encryptRecords(json,secret));
    }
    if(owner!==identity.value)return;
    saveText(encrypted?'WackyBooks-records.encrypted.json':'WackyBooks-records.json',json,client.capabilities>=3?send:null);
  }catch(e){notice.value=e.message;}
}

async function restore(event){
  const file=event.target.files[0];event.target.value='';if(!file)return;
  const owner=identity.value;
  try{
    if(file.size>encryptedRecordLimit)throw Error('备份文件过大');
    let data=JSON.parse(await file.text());
    if(encryptedRecords(data)){
      if(!canEncryptRecords())throw Error('请在 HTTPS 或本机浏览器中解密');
      const secret=await requestBackupPassword('import');
      if(!secret || owner!==identity.value)return;
      data=JSON.parse(await decryptRecords(data,secret));
    } else if(file.size>recordLimit)throw Error('明文备份超过 5 MB');
    if(owner!==identity.value||data.version!==1||data.origin!==location.origin||data.reader!==owner.readerKey||!Array.isArray(data.entries))throw Error('仅能恢复同一站点、同一账号的记录');
    const incoming=new Map();
    for(const [k,v] of data.entries){
      if(typeof v!=='string'||!validRecord(k,JSON.parse(v),owner.readerKey))throw Error('无效备份记录');
      if(localStorage.getItem(k)==null)incoming.set(k,v);
    }
    if(!incoming.size){notice.value='没有需要恢复的新记录';return;}
    if(!confirm('恢复 '+incoming.size+' 条缺失的记录并重新同步？只导入自己保存的备份。'))return;
    const added=[];
    try{for(const [k,v] of incoming){localStorage.setItem(k,v);added.push(k);}}
    catch(e){for(const k of added)localStorage.removeItem(k);throw e;}
    location.reload();
  }catch(e){notice.value='恢复失败，'+e.message;}
}
const locationOrigin = location.origin;
const diagnostic = ref('');
listen('diagnostic', data => { diagnostic.value = data.status; });
const state = ref({ tasks: [] });
const pending = shallowRef([]);
const flags = { awake: '阅读时保持亮屏', volume: '音量键翻页', lock: '打开应用时验证身份' };
const labels = { waiting: '等待自动重试', storage: '等待存储', queued: '排队中', running: '下载中', wifi: '等待 Wi-Fi', failed: '下载失败', paused: '已暂停' };
const size = n => n >= 1073741824 ? (n / 1073741824).toFixed(1) + ' GB' : n >= 1048576 ? (n / 1048576).toFixed(1) + ' MB' : Math.round((n || 0) / 1024) + ' KB';
function control(action, key, value) {
  if (action === 'cancel' && !confirm('取消下载并删除未完成的文件？')) return;
  send('downloads', { action, key, value });
}
listen('downloads', data => { state.value = data; });
const pendingError=ref('');
async function refresh() {
  pending.value = sync.pendingItems();
  if (client.capabilities && !document.hidden) {
    control('state');
    try {
      await sync.refreshNative();
      pending.value = sync.pendingItems();
      pendingError.value = '';
    } catch (error) { pendingError.value = error.message; }
  }
}
refresh();
const timer = setInterval(refresh, 1500);
onUnmounted(() => clearInterval(timer));
</script>
<template>
  <main class="content device">
    <section>
      <h2>进度同步</h2>
      <p>{{ sync.device }} · {{ identity.username }}</p>
      <p>待同步 {{ pending.length }} 项 · 冲突 {{ sync.conflicts.value.length + pending.filter(p=>p.issue || p.audioConflict).length }} 项</p>
      <p>最近确认 {{ sync.lastSync.value ? new Date(sync.lastSync.value).toLocaleString() : '暂无记录' }}</p>
      <button class="primary" :disabled="sync.syncing.value" @click="sync.manual().then(refresh)">{{ sync.syncing.value ? '正在同步…' : '立即同步' }}</button>
      <p v-if="pendingError" role="status">{{ pendingError }}</p>
      <article v-for="entry in pending" :key="entry.key">
        <strong>{{ entry.title }}</strong><p>{{ entry.type }} · {{ entry.error || '等待确认' }}</p>
        <template v-if="entry.visit">
          <p v-if="sync.versionChanged(entry.visit)">文件已更新，旧版停在 {{ sync.oldPosition(entry.visit) }}</p>
          <button v-if="sync.versionChanged(entry.visit)" @click="sync.reviewVersion(entry.visit).then(refresh)">参照旧位置重新定位</button>
          <button @click="sync.resolve(entry.visit,false).then(refresh)">使用服务器位置</button>
          <button v-if="entry.visit.next && (!entry.visit.next.ContentVersion || entry.visit.next.ContentVersion===entry.visit.remote.ContentVersion)" @click="sync.resolve(entry.visit,true).then(refresh)">保留本机位置</button>
        </template>
        <template v-else-if="entry.audioConflict">
          <p>本机 {{ clock(entry.position) }} · 服务器 {{ clock(entry.audioConflict.Position) }}</p>
          <button @click="send('offline')">到离线书架处理</button>
        </template>
        <template v-else>
          <p v-if="entry.issue?.local">本机 · {{ entry.issue.local }}</p>
          <p v-if="entry.issue?.current">服务器 · {{ entry.issue.current.Note || entry.issue.current.Quote || '已删除或无正文' }}</p>
          <button v-if="entry.issue?.canCopy" class="primary" @click="sync.resolveExtra(entry.key,entry.issue,true).then(refresh)">另存本机副本</button>
          <button v-if="entry.issue?.collectionVersion" class="primary" @click="sync.resolveExtra(entry.key,entry.issue,'collection').then(refresh)">应用收藏与标签到新版</button>
          <button v-if="entry.issue" @click="sync.resolveExtra(entry.key,entry.issue,false).then(refresh)">放弃本机修改</button>
          <button @click="sync.retryItem(entry.key).then(refresh)">重试此项</button>
        </template>
      </article>
      <details v-if="sync.recent.value.length"><summary>最近同步记录</summary>
        <p v-for="(row,i) in sync.recent.value" :key="i">{{ new Date(row.time).toLocaleString() }} · {{ row.label }}</p>
      </details>
    </section>
    <section v-if="identity.annotationLibrary"><AnnotationLibrary /></section>
    <section v-if="identity.offlineSync"><h2>账号与备份</h2>
      <button @click="listDevices()">查看登录设备</button>
      <button v-if="!client.capabilities || client.capabilities>=3" @click="backup()">备份阅读记录</button>
      <button v-if="canEncryptRecords() && (!client.capabilities || client.encryptedBackups)" @click="backup(true)">加密备份阅读记录</button>
      <button @click="restoreFile.click()">恢复记录</button><input hidden type="file" ref="restoreFile" accept="application/json,.json" @change="restore">
      <p>备份包含本机缓存的笔记、位置及待同步记录。仅补回缺失项，不覆盖已有数据。</p>
      <template v-if="client.capabilities>=3">
        <button @click="send('documents',{restore:false})">备份导入文档</button>
        <button v-if="client.encryptedBackups" @click="send('documents',{restore:false,encrypted:true})">加密备份导入文档</button>
        <button @click="send('documents',{restore:true})">恢复导入文档</button>
        <p>文档原件和阅读记录分开保存。换机时请同时恢复两份备份，密码需要自行保管。</p>
      </template>
      <dialog ref="passwordDialog" @close="closeBackupPassword">
        <form @submit.prevent="acceptBackupPassword">
          <h3>{{ passwordMode==='export' ? '设置备份密码' : '输入备份密码' }}</h3>
          <p v-if="passwordMode==='export'">请保管密码。应用无法找回备份密码。</p>
          <label>备份密码 <input v-model="password" type="password" maxlength="128" autocomplete="off" required></label>
          <label v-if="passwordMode==='export'">重复密码 <input v-model="repeatPassword" type="password" maxlength="128" autocomplete="off" required></label>
          <p v-if="passwordError" role="alert">{{ passwordError }}</p>
          <button type="button" @click="passwordDialog.close()">取消</button>
          <button type="submit">确定</button>
        </form>
      </dialog>
      <article v-for="device in devices" :key="device.ID"><strong>{{ device.Name || '其他设备' }} {{ device.Current?' · 本机':'' }}</strong>
        <p>最近活动 {{ device.Last.startsWith('0001')?'暂无记录':new Date(device.Last).toLocaleString() }}</p>
        <button v-if="!device.Current" @click="listDevices(device.ID)">注销此设备</button>
      </article>
    </section>
    <template v-if="client.capabilities">
      <section>
        <h2>离线下载</h2>
        <p>已保存 {{ state.count || 0 }} 项 · 占用 {{ size(state.used) }}{{ state.free==null ? '' : ' · 可用 '+size(state.free) }}</p>
        <label><input type="checkbox" :checked="state.wifi" @change="control('wifi','',$event.target.checked)"> 仅使用 Wi-Fi 下载</label>
        <template v-if="client.capabilities >= 3">
          <label><input type="checkbox" :checked="subscriptions.autoFavorite.value" @change="subscriptions.favorite($event.target.checked)"> 在本机在线收藏时自动下载</label>
          <details v-if="subscriptions.albums.value.length"><summary>已订阅专辑 · {{ subscriptions.albums.value.length }}</summary>
            <button @click="subscriptions.refresh">检查新增曲目</button>
            <p v-if="client.periodicAlbums">离开应用后也会定期检查。检查时间由 Android 调度，需要当前站点的有效登录。</p>
            <article v-for="a in subscriptions.albums.value" :key="a.library+'/'+a.name">{{ a.name }} <button @click="subscriptions.remove(a)">取消订阅</button></article>
          </details>
          <label v-if="state.encrypted!==undefined"><input type="checkbox" :checked="state.encrypted" @change="control('encrypted','',$event.target.checked)"> {{ state.attachmentEncryption ? '加密新下载和导入的文件' : '加密新下载和导入的主文件' }}</label>
          <p v-if="state.encrypted && state.stagingEncryption">仅本机可解密。临时下载、入库文件和离线书架中的进度及笔记缓存都会加密。可在离线书架批量加密旧副本。网页待同步记录及导出的备份仍需妥善保护。</p>
          <p v-else-if="state.encrypted && state.attachmentEncryption">仅本机可解密。已有主文件和附件可在离线书架批量加密。临时文件、记录及导出备份不加密。加密时需额外空间。</p>
          <p v-else-if="state.encrypted">仅本机可解密。旧文件可重新下载。临时文件、字幕、封面、记录及导出备份不加密。加密时需额外空间。</p>
          <label><input type="checkbox" :checked="state.prefetch" @change="control('prefetch','',$event.target.checked)"> 顺序播放时预下载下一首音频</label>
          <label v-if="state.directoryPicker || state.volumes?.length>1 || state.destination && state.destination!=='internal'">新下载保存到
            <select :value="state.destination" @change="control('destination','',$event.target.value)">
              <option v-if="state.destinationAvailable===false" :value="state.destination" disabled>原目录不可用</option>
              <option v-for="v in state.volumes" :value="v.id" :key="v.id">{{ v.label }}{{ v.free==null ? '' : ' · 可用 '+size(v.free) }}</option>
            </select>
            <small>已下载文件及本机导入文档保留在原位置。</small>
          </label>
          <button v-if="state.directoryPicker" @click="control('pickDirectory')">选择或重新授权下载目录</button>
          <label>同时下载 <select :value="state.parallel || 1" @change="control('parallel','',+$event.target.value)"><option v-for="n in 3" :key="n" :value="n">{{ n }} 项</option></select></label>
          <label>单任务限速 <select :value="state.rate || 0" @change="control('rate','',+$event.target.value)"><option :value="0">不限速</option><option v-for="n in [128,512,1024,2048,4096,8192]" :key="n" :value="n">{{ n }} KB/s</option></select></label>
          <label><input type="checkbox" :checked="state.updateFiles" @change="control('updateFiles','',$event.target.checked)"> 登录后自动重新下载已更新的文件</label>
        </template>
        <button @click="send('offline')">打开离线书架</button>
        <template v-if="state.tasks.length"><button @click="control('pause','*')">全部暂停</button><button @click="control('retry','*')">全部继续</button></template>
        <article v-for="task in state.tasks" :key="task.key">
          <strong>{{ task.title }}</strong>
          <p>{{ labels[task.state] }} · {{ size(task.done) }} {{ task.size > 0 ? '/ ' + size(task.size) : '' }}
            <template v-if="task.speed > 0 && task.state === 'running'"> · {{ size(task.speed) }}/秒 <span v-if="task.size > 0"> · 约 {{ Math.ceil((task.size-task.done)/task.speed) }} 秒</span></template>
          </p>
          <p v-if="['failed','waiting','storage'].includes(task.state)">{{ task.error }}</p>
          <progress :value="task.size > 0 ? task.done : undefined" :max="Math.max(task.size, 1)" />
          <button v-if="['queued','running','wifi','waiting'].includes(task.state)" @click="control('pause',task.key)">暂停</button>
          <button v-else @click="control('retry',task.key)">{{ task.state === 'failed' ? '重试' : '继续' }}</button>
          <button v-if="task.state==='queued' && client.capabilities>=3" @click="control('first',task.key)">优先下载</button>
          <button @click="control('cancel',task.key)">取消</button>
        </article>
      </section>
      <section><h2>本机设置</h2>
        <label v-for="(name,key) in flags" :key="key"><input :checked="client[key]" type="checkbox" :disabled="key==='lock' && !client.secure" @change="send('preferences',{ [key]:$event.target.checked })"> {{ name }}</label>
        <label>阅读亮度 <input type="range" min="0" max="100" :value="Math.max(0,client.brightness*100)" @change="send('preferences',{brightness:Number($event.target.value)/100 || -1})"> {{ client.brightness < 0 ? '跟随系统' : Math.round(client.brightness*100)+'%' }}</label>
        <p>Android {{ client.android }} · WebView {{ client.webview }} · 应用 {{ client.version }}</p>
        <p>{{ locationOrigin }} · 服务端 {{ identity.version }}</p>
        <p v-if="diagnostic" role="status">{{ diagnostic }}</p>
        <button @click="diagnostic='正在测试…';send('diagnose')">测试连接</button>
        <button @click="send('settings')">管理服务器</button><button @click="send('checkUpdate')">检查更新</button>
      </section>
    </template>
  </main>
</template>
<style scoped>
.device {width:100%; max-width:740px;margin:auto;align-self:start;overflow-wrap:anywhere}
section {padding:clamp(16px,4vw,26px);margin-bottom:16px;background:var(--panel);border:1px solid var(--line);border-radius:16px}
h2 {font-size:1.2rem;margin-bottom:12px}p,label {display:block;color:var(--muted);font-size:14px;margin:9px 0}label {color:inherit;padding:4px 0}
select{color:inherit;background:var(--paper);padding:6px;border-radius:8px;border:1px solid var(--line)}button {padding:8px 12px;margin:4px 8px 0 0;border:1px solid var(--line);border-radius:9px;color:var(--accent-dark)}.primary {background:var(--accent);color:var(--panel)}
details{margin-top:14px}summary{cursor:pointer;color:var(--accent-dark)}article {border-top:1px solid var(--line);padding-top:14px;margin-top:14px}progress {display:block;width:100%;height:6px;margin-bottom:10px}input,progress {vertical-align:middle;accent-color:var(--accent)}
</style>
