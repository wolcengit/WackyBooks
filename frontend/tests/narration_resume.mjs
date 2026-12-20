import assert from 'node:assert/strict';
import { test } from 'node:test';
import { narrate, narrationBookmark, stopNarration } from '../src/lib/readingTools.js';

test('interrupted narration resumes at the last unspoken paragraph', async () => {
  const store=new Map();
  globalThis.localStorage={getItem:key=>store.get(key)??null,setItem:(key,value)=>store.set(key,value),removeItem:key=>store.delete(key)};
  globalThis.window=new EventTarget();
  const spoken=[];
  let stopOnSecond=true;
  function send(type,{text,token}) {
    assert.equal(type,'speak');
    if(!text)return;
    spoken.push(text);
    queueMicrotask(()=>{
      if(stopOnSecond && text==='Second paragraph.')stopNarration(send);
      else window.dispatchEvent(new CustomEvent('wb:speechDone',{detail:{token,ok:true}}));
    });
  }
  const source={titles:['One'],sectionText:async()=> 'First paragraph.\nSecond paragraph.\nThird paragraph.'};
  const key='sample',version='v1',failed=error=>assert.fail(error);
  await narrate(source,0,()=>{},send,1,failed,{key,version});
  assert.deepEqual(spoken,['First paragraph.','Second paragraph.']);
  assert.equal(narrationBookmark(key,version).offset,'First paragraph.\n'.length);
  assert.equal(narrationBookmark(key,'v2'),null);
  stopOnSecond=false;
  await narrate(source,0,()=>{},send,1,failed,{key,version,resume:true});
  assert.deepEqual(spoken,['First paragraph.','Second paragraph.','Second paragraph.','Third paragraph.']);
  assert.equal(narrationBookmark(key,version),null);
});
