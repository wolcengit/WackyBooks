import { onUnmounted, ref, watch } from 'vue';
import { client } from './index.js';
import { enqueue, canDownload } from './download.js';

// Only subscribe to a specific album after an explicit choice on this device.
export function useSubscriptions(session,audio) {
  const albums=ref([]),autoFavorite=ref(false);
  const key=()=> 'wackybooks:subscriptions:'+session.identity.value?.readerKey;
  function persist(){
    localStorage.setItem(key(),JSON.stringify({albums:albums.value,autoFavorite:autoFavorite.value}));
  }
  function favorite(enabled){autoFavorite.value=enabled;persist();}
  function remove(entry){albums.value=albums.value.filter(a=>a!==entry);persist();}
  function subscribe(group,library){
    if(!group?.Name||!confirm('订阅《'+group.Name+'》？从下次检查起，新增曲目将自动下载到本机。'))return;
    const entry={name:group.Name,library:String(group.Library||library||''),seen:[]};
    albums.value.push(entry);persist();refresh();
  }
  let running=false,again=false;
  async function refresh(){
    if(running){again=true;return;}
    const owner=session.identity.value;
    if(!owner||!session.signed.value||client.capabilities<3||document.hidden||!navigator.onLine)return;
    running=true;
    try {
      for(const entry of [...albums.value]){
        const seen=new Set(entry.seen),next=[],fresh=[];
        for(let offset=0;;){
          const batch=await audio.list({view:'tracks',album:entry.name,library:entry.library,offset,limit:100});
          if(owner!==session.identity.value||!session.signed.value||!albums.value.includes(entry))break;
          for(const item of batch.items){next.push(item.ID);if(entry.initialized&&!seen.has(item.ID)&&canDownload(item))fresh.push(item);}
          offset+=batch.items.length;
          if(!batch.items.length||offset>=batch.total){
            for(let i=0;i<fresh.length;i+=50)enqueue(fresh.slice(i,i+50),{automatic:true});
            entry.seen=next;entry.initialized=true;persist();break;
          }
        }
      }
    }catch(e){if(owner===session.identity.value)session.notice.value='订阅检查失败，联网后重试。'+e.message;}
    finally{running=false;if(again){again=false;void refresh();}}
  }
  watch([session.signed,()=>client.capabilities,()=>session.identity.value?.readerKey],([signed,level])=>{
    albums.value=[];autoFavorite.value=false;
    if(!signed||level<3||!session.identity.value?.readerKey)return;
    try {const saved=JSON.parse(localStorage.getItem(key()));albums.value=saved?.albums||[];autoFavorite.value=!!saved?.autoFavorite;}catch{}
    void refresh();
  },{immediate:true});
  watch(session.scanPending,(busy,last)=>{if(!busy&&last)void refresh();});
  window.addEventListener('online',refresh);document.addEventListener('visibilitychange',refresh);
  onUnmounted(()=>{window.removeEventListener('online',refresh);document.removeEventListener('visibilitychange',refresh);});
  return {albums,autoFavorite,favorite,subscribe,remove,refresh};
}
