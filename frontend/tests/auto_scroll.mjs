import assert from 'node:assert/strict';
import { test } from 'node:test';
import { autoScrollRate, startAutoScroll } from '../src/lib/autoScroll.js';

test('auto scroll advances only while visible and stops on the final section', () => {
  const real={setInterval,clearInterval};
  globalThis.document={hidden:false};
  let timer;
  globalThis.setInterval=callback=>{timer=callback;return 1;};
  globalThis.clearInterval=()=>{timer=null;};
  let page=0,stops=0,dialog=false;
  const el={scrollTop:0,clientHeight:10,scrollHeight:26,scrollBy(x,y){this.scrollTop=Math.min(this.scrollHeight-this.clientHeight,this.scrollTop+y);}};
  try {
    startAutoScroll({
      container:()=>el,atEnd:()=>page===1,canTurn:()=>true,rate:()=>2,
      advance:()=>{page++;el.scrollTop=0;},paused:()=>dialog,stopped:()=>stops++,
    });
    for(let i=0;i<4;i++)timer();
    assert.equal(el.scrollTop,16);
    document.hidden=true;
    for(let i=0;i<50;i++)timer();
    assert.equal(page,0);
    document.hidden=false;
    for(let i=0;i<4;i++)timer();
    assert.equal(page,1);
    dialog=true;
    timer();
    assert.equal(el.scrollTop,0);
    dialog=false;
    for(let i=0;i<5;i++)timer();
    assert.equal(stops,1);
    assert.equal(timer,null);
    assert.equal(autoScrollRate(900),1);
  } finally {Object.assign(globalThis,real);}
});
