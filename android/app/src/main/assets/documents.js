// Read only document text. Do not render embedded styles, links, macros or relationships.
import { JSZip } from '/vendor/readers/prose.js';
export const office=['docx','pptx','xlsx','odt','odp','ods'];
const fail=()=>{throw Error('文件过大、加密或结构不受支持');};
async function bytes(response,limit){
  if(+response.headers.get('content-length')>limit)fail();
  const blob=await response.blob();if(blob.size>limit)fail();return blob.arrayBuffer();
}
export async function officeText(response,format,signal){
  const zip=await JSZip.loadAsync(await bytes(response,48<<20));
  const paths=Object.keys(zip.files);if(paths.length>10000)fail();
  let remaining=16<<20;
  async function documentAt(path){
    signal.throwIfAborted();
    const file=zip.file(path);if(!file)fail();
    const data=await new Promise((resolve,reject)=>{
      const stream=file.internalStream('uint8array'),chunks=[];
      stream.on('data',chunk=>{
        remaining-=chunk.length;
        if(remaining<0||signal.aborted){stream.pause();reject(Error('文档超过预览限制'));return;}
        chunks.push(chunk);
      }).on('error',reject).on('end',()=>resolve(new Blob(chunks))).resume();
    });
    const xml=await data.text();if(/<!DOCTYPE/i.test(xml))fail();
    const doc=new DOMParser().parseFromString(xml,'application/xml');
    if(doc.getElementsByTagName('parsererror').length)fail();return doc;
  }
  const all=(node,name)=>Array.from(node.getElementsByTagNameNS('*',name));
  const texts=(node,tag)=>all(node,tag).map(x=>x.textContent).join('');
  const ordered=re=>paths.filter(path=>re.test(path)).sort((a,b)=>a.localeCompare(b,'en',{numeric:true}));
  const result=[];
  if(format==='xlsx'){
    const strings=zip.file('xl/sharedStrings.xml')?all(await documentAt('xl/sharedStrings.xml'),'si').map(x=>texts(x,'t')):[];
    let length=0;
    for(const name of ordered(/^xl\/worksheets\/sheet\d+\.xml$/)){
      result.push(name.split('/').pop().slice(0,-4));
      for(const row of all(await documentAt(name),'row')){
        result.push(all(row,'c').map(cell=>{
          const v=texts(cell,'v');const value=cell.getAttribute('t')==='s'?strings[+v]||'':v||texts(cell,'t');
          if((length+=value.length+1)>8e6)fail();return value;
        }).join('\t'));
      }
    }
  }else{
    const parts=format==='docx'?['word/document.xml']:format==='pptx'?ordered(/^ppt\/slides\/slide\d+\.xml$/):['content.xml'];
    for(const name of parts){
      const doc=await documentAt(name);
      if(format==='pptx')result.push('第 '+name.match(/\d+/)[0]+' 页');
      for(const p of all(doc,'p'))result.push(format.startsWith('od')?p.textContent:texts(p,'t'));
    }
  }
  const output=result.join('\n').trim();if(!output)fail();return output;
}

// Convert regular image entries in a local TAR or gzip-compressed TAR to CBZ.
export async function comic(response,signal){
  const limit=96<<20;
  let data=new Uint8Array(await bytes(response,limit));
  if(data[0]===0x1f && data[1]===0x8b){
    if(!globalThis.DecompressionStream)fail();
    const reader=new Blob([data]).stream().pipeThrough(new DecompressionStream('gzip')).getReader();
    const chunks=[];let total=0;
    try{
      for(;;){
        signal.throwIfAborted();
        const {done,value}=await reader.read();
        if(done)break;
        if((total+=value.length)>limit)fail();
        chunks.push(value);
      }
      data=new Uint8Array(await new Blob(chunks).arrayBuffer());
    }finally{await reader.cancel().catch(()=>{});}
  }
  const zip=new JSZip(),decoder=new TextDecoder(),pages=[];
  const order=new Intl.Collator('und',{numeric:true});
  for(let i=0;i+512<=data.length;){
    signal.throwIfAborted();
    const field=(start,n)=>decoder.decode(data.subarray(i+start,i+start+n)).split('\0')[0].trim();
    const base=field(0,100),prefix=field(345,155);
    if(!base)break;
    const name=prefix?prefix+'/'+base:base;
    const length=field(124,12);if(!/^[0-7]+$/.test(length))fail();
    const n=parseInt(length,8),type=data[i+156];i+=512;
    if(n>data.length-i)fail();
    const ext=name.match(/\.(jpe?g|png|webp|gif|bmp|avif)$/i)?.[1];
    if(ext && (type===0||type===48)&&!name.startsWith('__MACOSX/')&&!base.startsWith('.')){
      if(pages.length>=3000||n<=0||n>24<<20)fail();
      pages.push({name,ext:ext.toLowerCase(),data:data.subarray(i,i+n)});
    }
    i+=Math.ceil(n/512)*512;
  }
  if(!pages.length)fail();
  pages.sort((a,b)=>order.compare(a.name,b.name));
  pages.forEach((p,i)=>zip.file(String(i+1).padStart(5,'0')+'.'+p.ext,p.data));
  return new Response(await zip.generateAsync({type:'blob',compression:'STORE'}));
}
