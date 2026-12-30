// Display literal paths without changing their actual text or wire value.
// CSS indicator is deliberately distinct from the selectable filename.
import {esc} from './ui.mjs';
const ws=c=>/^\p{White_Space}$/u.test(c);
const type=c=>c===' '?'space':c==='\u00a0'?'NBSP':'U+'+c.codePointAt(0).toString(16).toUpperCase().padStart(4,'0');
function counts(chars){
 const m=new Map();for(const c of chars){const t=type(c);m.set(t,(m.get(t)||0)+1);}
 return [...m].map(([t,n])=>n+' '+t+(n!==1&&t==='space'?'s':'')).join(' + ');
}
export function pathSpaceNote(path){
 const parts=String(path??'').split('/'),notes=[];
 for(const [i,part] of parts.entries()){
  const c=Array.from(part);if(!c.length)continue;
  let a=0,z=c.length;while(a<c.length&&ws(c[a]))a++;
  if(a===c.length){notes.push((parts.length>1?'Part '+(i+1)+' ':'')+'whitespace-only: '+counts(c));continue;}
  while(z>a&&ws(c[z-1]))z--;
  if(a||z<c.length)notes.push((parts.length>1?'Part '+(i+1)+' ':'')+[a?'leading '+counts(c.slice(0,a)):'',z<c.length?'trailing '+counts(c.slice(z)):''].filter(Boolean).join(', '));
 }
 return notes.join('; ');
}
export function exactPathTitle(path){
 const note=pathSpaceNote(path);
 return 'Exact path: ⟦'+String(path??'')+'⟧'+(note?' ('+note+')':'');
}
export function exactPathAria(prefix,path){
 const note=pathSpaceNote(path);
 return prefix+String(path??'')+(note?' — '+note:'');
}
const shortNote=note=>note.length>100?note.slice(0,97)+'…':note;
export function exactPathAttrs(path,classes=''){
 const note=pathSpaceNote(path);
 return 'class="'+esc((classes?classes+' ':'')+'exact-path')+'" title="'+esc(exactPathTitle(path))+'"'+(note?' data-path-space="'+esc(shortNote(note))+'"':'');
}
export function decorateExactPath(el,path){
 const text=String(path??''),note=pathSpaceNote(text);
 el.textContent=text;el.classList.add('exact-path');el.title=exactPathTitle(text);
 if(note)el.dataset.pathSpace=shortNote(note);else delete el.dataset.pathSpace;
 return el;
}
