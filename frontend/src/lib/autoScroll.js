export const autoScrollRateKey='wb-auto-scroll-rate';
export const autoScrollRates={'0.5':'0.5×',1:'1×',1.5:'1.5×',2:'2×'};
export function autoScrollRate(value) {
  return Object.hasOwn(autoScrollRates,value) ? Number(value) : 1;
}

// Resume the current chapter when a settings dialog closes or the tab returns
// to the foreground. Waiting time in a hidden page never triggers a page turn.
export function startAutoScroll({container,atEnd,canTurn,advance,paused,rate,stopped}) {
  const stepMs=100;
  let elapsed=0,active=true;
  function stop(){
    if(!active)return;
    active=false;clearInterval(timer);stopped();
  }
  const timer=setInterval(()=>{
    if(document.hidden || paused()){elapsed=0;return;}
    const speed=autoScrollRate(rate());
    const el=container();
    if(el && el.scrollTop+el.clientHeight<el.scrollHeight-1) {
      el.scrollBy(0,Math.max(1,Math.round(speed*2)));
      elapsed=0;
      return;
    }
    if(atEnd() || !canTurn()){stop();return;}
    elapsed+=stepMs;
    if(elapsed>=Math.round((el?800:18000)/speed)){elapsed=0;advance();}
  },stepMs);
  return stop;
}
