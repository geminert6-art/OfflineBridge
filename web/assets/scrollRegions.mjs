// Make genuinely clipped review regions keyboard-scrollable without adding
// arbitrary tab stops to nonoverflowing lists or lists with focusable rows.
export const needsScrollableFocus=(overflowing,hasFocusable)=>!!overflowing&&!hasFocusable;
const selector='[data-scroll-region]';
const focusable='a[href],button:not(:disabled),input:not(:disabled):not([type=hidden]),select:not(:disabled),textarea:not(:disabled),summary,[tabindex]:not([tabindex="-1"])';
function visibleFocusable(el){
 return [...el.querySelectorAll(focusable)].some(x=>x.getClientRects().length&&!x.closest('[hidden],[inert]')&&getComputedStyle(x).visibility!=='hidden');
}
function syncOne(el){
 const css=getComputedStyle(el),visible=el.getClientRects().length&&el.clientHeight>0;
 const overflowing=visible&&((/^(auto|scroll)$/.test(css.overflowY)&&el.scrollHeight>el.clientHeight+1)||(/^(auto|scroll)$/.test(css.overflowX)&&el.scrollWidth>el.clientWidth+1));
 const needs=needsScrollableFocus(overflowing,visibleFocusable(el));
 if(needs){
   el.setAttribute('tabindex','0');el.setAttribute('role','region');el.setAttribute('aria-label',el.dataset.scrollRegion);el.dataset.scrollFocusOwned='true';
 }else if(el.dataset.scrollFocusOwned){
   el.removeAttribute('tabindex');el.removeAttribute('role');el.removeAttribute('aria-label');delete el.dataset.scrollFocusOwned;
 }
}
export function bindScrollableRegions(host){
 let frame=0,disposed=false;
 const sync=()=>{if(!disposed)for(const el of host.querySelectorAll(selector))syncOne(el);};
 const schedule=()=>{if(disposed||frame)return;frame=requestAnimationFrame(()=>{frame=0;sync();});};
 const changes=new MutationObserver(schedule);
 changes.observe(host,{childList:true,subtree:true,characterData:true,attributes:true,attributeFilter:['hidden','open','disabled','class','style']});
 const layout=typeof ResizeObserver==='function'?new ResizeObserver(schedule):null;
 layout?.observe(host);
 window.addEventListener('resize',schedule);
 host.addEventListener('toggle',schedule,true);
 return {sync,dispose(){disposed=true;changes.disconnect();layout?.disconnect();window.removeEventListener('resize',schedule);host.removeEventListener('toggle',schedule,true);if(frame)cancelAnimationFrame(frame);}};
}
