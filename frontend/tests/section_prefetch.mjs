import assert from 'node:assert/strict';
import { test } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import { sectionPrefetch } from '../src/lib/sectionPrefetch.js';

test('only the adjacent response for this reader can be reused', async () => {
  const view = Object.assign(new EventTarget(), { hidden:false });
  globalThis.document = view;
  Object.defineProperty(globalThis, 'navigator', { configurable:true,
    value:{ onLine:true, connection:{ saveData:false } },
  });
  const requests=[];
  globalThis.fetch=async (url,{signal})=>{
    requests.push(url);
    if(url==='/chapter/4') return new Response('too large for the cache');
    if(url==='/chapter/5') return new Response('needs login',{status:401});
    signal.throwIfAborted();
    return new Response('chapter',{headers:{'X-Text-Page':url.split('/').at(-1)}});
  };
  const controller=new AbortController();
  const cache=sectionPrefetch(controller.signal,index=>'/chapter/'+index,10);
  cache.next(0,6,false);
  await delay(500);
  assert.deepEqual(requests,[]);
  cache.next(0,6,true);
  await delay(500);
  assert.deepEqual(requests,['/chapter/1']);
  navigator.onLine=false;
  const saved=cache.take(1);
  assert.equal(saved.headers.get('X-Text-Page'),'1');
  assert.equal(await saved.text(),'chapter');
  assert.equal(cache.take(1),null);
  navigator.onLine=true;
  cache.next(1,6,true);
  view.hidden=true;
  view.dispatchEvent(new Event('visibilitychange'));
  await delay(500);
  assert.deepEqual(requests,['/chapter/1']);
  view.hidden=false;
  navigator.connection.saveData=true;
  cache.next(2,6,true);
  await delay(500);
  assert.deepEqual(requests,['/chapter/1']);
  navigator.connection.saveData=false;
  cache.next(3,6,true);
  await delay(500);
  assert.equal(requests.at(-1),'/chapter/4');
  assert.equal(cache.take(4),null);
  cache.next(4,6,true);
  await delay(500);
  assert.equal(requests.at(-1),'/chapter/5');
  assert.equal(cache.take(5),null);
  cache.next(5,6,true);
  cache.next(1,6,true);
  controller.abort();
  await delay(500);
  assert.deepEqual(requests,['/chapter/1','/chapter/4','/chapter/5']);
});
