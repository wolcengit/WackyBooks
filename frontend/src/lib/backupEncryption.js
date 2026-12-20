export const recordLimit=5_000_000;
export const encryptedRecordLimit=6_700_000;
const format='wackybooks-records';
const schema=2;
const iterations=600_000;
const encoder=new TextEncoder();
const aad=encoder.encode(format+'\0'+schema);

export const encryptedRecords=header=>header?.format===format && header.version===schema;
export const canEncryptRecords=()=>!!globalThis.crypto?.subtle;

function encode(bytes){
  let result='';
  for(let i=0;i<bytes.length;i+=0x8000)result+=String.fromCharCode(...bytes.subarray(i,i+0x8000));
  return btoa(result);
}
function decode(value,max){
  if(typeof value!=='string'||value.length>Math.ceil(max/3)*4)throw Error('无效的加密备份');
  const text=atob(value);
  if(text.length>max)throw Error('无效的加密备份');
  return Uint8Array.from(text,v=>v.charCodeAt(0));
}
async function key(password,salt,usage){
  if(!canEncryptRecords())throw Error('加密备份需要 HTTPS 或本机浏览器');
  if(typeof password!=='string'||password.length<1||password.length>128)throw Error('密码长度无效');
  const material=await crypto.subtle.importKey('raw',encoder.encode(password),'PBKDF2',false,['deriveKey']);
  return crypto.subtle.deriveKey({name:'PBKDF2',hash:'SHA-256',salt,iterations},material,
    {name:'AES-GCM',length:256},false,[usage]);
}
export async function encryptRecords(json,password){
  const bytes=encoder.encode(json);
  if(password.length<10 || bytes.length>recordLimit)throw Error('密码至少需要 10 个字符，记录最多 5 MB');
  const salt=crypto.getRandomValues(new Uint8Array(16));
  const iv=crypto.getRandomValues(new Uint8Array(12));
  const ciphertext=await crypto.subtle.encrypt({name:'AES-GCM',iv,additionalData:aad},
    await key(password,salt,'encrypt'),bytes);
  return {format,version:schema,salt:encode(salt),iv:encode(iv),data:encode(new Uint8Array(ciphertext))};
}
export async function decryptRecords(header,password){
  if(!encryptedRecords(header))throw Error('不支持此加密备份版本');
  const salt=decode(header.salt,16),iv=decode(header.iv,12),data=decode(header.data,recordLimit+16);
  if(salt.length!==16||iv.length!==12||data.length<17)throw Error('无效的加密备份');
  const secret=await key(password,salt,'decrypt');
  try{
    const bytes=await crypto.subtle.decrypt({name:'AES-GCM',iv,additionalData:aad},secret,data);
    return new TextDecoder('utf-8',{fatal:true}).decode(bytes);
  }catch{throw Error('密码错误或备份文件已损坏');}
}
