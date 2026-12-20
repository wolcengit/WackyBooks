// Only reading data may be restored. Device policies and queues are never imported.
const object = x => x !== null && typeof x === 'object' && !Array.isArray(x);
const id = x => Number.isSafeInteger(x) && x > 0;
const token = x => typeof x === 'string' && /^[a-zA-Z0-9_-]{8,80}$/.test(x);
const list = x => Array.isArray(x) && x.every(t => typeof t === 'string' && t.length <= 120);
const mark = m => object(m) && token(m.UID) && Number.isSafeInteger(m.Position) && m.Position >= 0 &&
  [m.Note,m.Quote,m.Color].every(x => x == null || typeof x === 'string') && typeof m.ContentVersion === 'string';
const progress = (x,reader) => object(x) && ['track','book'].includes(x.kind) && id(x.id) && object(x.data) &&
  x.data.ReaderKey === reader && (x.data.ID === x.id || x.kind === 'track' && x.data.ID == null) &&
  token(x.data.MutationID) && Number.isFinite(x.data.Position) && x.data.Position >= 0 &&
  Number.isSafeInteger(x.data.BaseRevision) && typeof x.data.ContentVersion === 'string';

export function recordKey(k,reader) {
  if(typeof k !== 'string')return false;
  const [prefix,type,owner,key,part,...tail]=k.split(':');
  if(prefix!=='wackybooks'||owner!==reader||!key||tail.length)return false;
  if(type==='shelf')return /^(book|track|local)-[1-9]\d*$/.test(key) && (part===undefined || part==='position'&&key.startsWith('local-'));
  if(part!==undefined)return false;
  if(type==='progress')return /^(?:[a-f0-9]{32}|native-[a-zA-Z0-9_-]{8,80}|offline-book-[1-9]\d*)$/.test(key);
  return type==='offline' && /^(?:(?:note|time)-[a-zA-Z0-9_-]{8,80}|collection-(?:book|track)-[1-9]\d*)$/.test(key);
}
const shelfFields=['marks','tags','favorite','last','lists'];

export function exportRecord(k,value,reader) {
  const record=JSON.parse(value);
  const [,type,,,part]=k.split(':');
  // Progress display flags and device settings may share the shelf object.
  const copy=type==='shelf' && !part && object(record) ?
    Object.fromEntries(shelfFields.filter(field=>Object.hasOwn(record,field)).map(field=>[field,record[field]])) : record;
  if(!validRecord(k,copy,reader))throw Error('存在无法备份的阅读记录，请先同步');
  return JSON.stringify(copy);
}

export function validRecord(k,x,reader) {
  if(!recordKey(k,reader)||!object(x))return false;
  const [,type,,key,part]=k.split(':');
  if(type==='progress'||part==='position')return progress(x,reader) &&
    (!part || key==='local-'+x.id) && (!key.startsWith('offline-') || key==='offline-book-'+x.id && x.kind==='book');
  if(type==='shelf')return Object.keys(x).every(v=>shelfFields.includes(v)) &&
    (x.marks===undefined||Array.isArray(x.marks)&&x.marks.every(mark)) &&
    (x.tags===undefined||list(x.tags)) && (x.favorite===undefined||typeof x.favorite==='boolean') &&
    (x.last===undefined||Number.isFinite(x.last)) &&
    (x.lists===undefined||object(x.lists)&&Object.entries(x.lists).every(([name,member])=>name.length>0&&name.length<=120&&typeof member==='boolean'));
  if(x.ReaderKey!==reader||!id(x.ID)||typeof x.ContentVersion!=='string')return false;
  if(x.Collection===true)return ['track','book'].includes(x.Kind)&&key==='collection-'+x.Kind+'-'+x.ID&&list(x.Add)&&list(x.Remove)&&
    (x.Favorite===undefined||typeof x.Favorite==='boolean')&&!x.Visit&&!x.UID;
  if(x.Visit)return key==='time-'+x.Visit&&token(x.Visit)&&id(x.ElapsedMS)&&x.ElapsedMS<=86400000&&!x.UID;
  return key==='note-'+x.UID&&mark(x)&&token(x.MutationID);
}
