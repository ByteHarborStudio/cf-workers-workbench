// A synchronous gate shared across all pages and child panels. React state
// alone is not a lock: a second click can arrive before the next render.
export class ActionGate {
 private owner: symbol|null=null;
 private readonly onChange:(busy:boolean)=>void;
 constructor(onChange:(busy:boolean)=>void){this.onChange=onChange}
 get busy(){return this.owner!==null}
 acquire(): (()=>void)|null {
  if(this.owner!==null)return null;
  const owner=Symbol();this.owner=owner;this.onChange(true);
  return ()=>{if(this.owner!==owner)return;this.owner=null;this.onChange(false)};
 }
}
