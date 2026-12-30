// At most one active read and one coalesced trailing forced read.
export class StateRefreshQueue {
  constructor(read, stopped=()=>false){this.read=read;this.stopped=stopped;this.running=null;this.queued=null;}
  request(force=false){
    if(this.stopped())return Promise.resolve();
    if(this.running){
      if(!force)return Promise.resolve();
      if(!this.queued){
        const start=()=>{this.queued=null;return this.request(true);};
        this.queued=this.running.then(start,start);
      }
      return this.queued;
    }
    const current=Promise.resolve().then(()=>this.stopped()?undefined:this.read(force)).finally(()=>{if(this.running===current)this.running=null;});
    this.running=current;return current;
  }
}
