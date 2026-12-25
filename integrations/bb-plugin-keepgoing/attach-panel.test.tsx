import { test } from "node:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import type { AttachResult } from "./attach-contract.ts";
const dom=new JSDOM("<!doctype html><html><body></body></html>",{url:"https://example.com"});
Object.assign(globalThis,{window:dom.window,document:dom.window.document,HTMLElement:dom.window.HTMLElement,IS_REACT_ACT_ENVIRONMENT:true});
Object.defineProperty(globalThis,"navigator",{value:dom.window.navigator,configurable:true});
const {render,fireEvent,cleanup}=await import("@testing-library/react");
const {AttachPanel}=await import("./attach-panel.tsx");
const id="loop_0123456789abcdef0123456789abcdef";

test("attachment requires list, selection, preview and explicit click; lost response offers status without replay or startup",async()=>{
  const calls:string[]=[];let attached=false,changed=0;
  const call=async(input:{action:string;registryId?:string;ticket?:string}):Promise<AttachResult>=>{
    calls.push(input.action);
    if(input.action==="list")return {ok:true,message:"Choose",candidates:[{registryId:id,loop:"example-loop"}]};
    assert.equal(input.registryId,id);
    if(input.action==="preview")return {ok:true,message:"Preview existing loop",ticket:"example-ticket"};
    if(input.action==="attach"){assert.equal(input.ticket,"example-ticket");attached=true;throw new Error("PRIVATE lost response");}
    return {ok:true,attached,message:attached?"Existing attachment verified; checks failing despite responsive daemon":"Not attached"};
  };
  const ui=render(<AttachPanel threadId="thr_successor" call={call} onChanged={()=>changed++}/>);
  try{
    assert.equal(calls.length,0);fireEvent.click(ui.getByRole("button",{name:"Find registered loops"}));
    await ui.findByLabelText("Registered loop");
    fireEvent.change(ui.getByLabelText("Registered loop"),{target:{value:id}});
    assert.equal((ui.getByRole("button",{name:"Preview attachment"})as HTMLButtonElement).disabled,false);
    fireEvent.click(ui.getByRole("button",{name:"Preview attachment"}));await ui.findByText("Preview existing loop");
    assert.equal(calls.includes("attach"),false);
    fireEvent.click(ui.getByRole("button",{name:"Attach existing loop"}));await ui.findByRole("alert");
    assert.equal(ui.queryByRole("button",{name:"Attach existing loop"}),null);assert.ok(!ui.container.textContent?.includes("PRIVATE"));
    fireEvent.click(ui.getByRole("button",{name:"Check attachment status"}));await ui.findByText(/Existing attachment verified/);
    assert.equal(changed,1);assert.equal(calls.filter(c=>c==="attach").length,1);assert.ok(!calls.some(c=>["create","start","resume"].includes(c)));
  }finally{cleanup();}
});

test("empty registry gives a recovery instruction without suggesting automatic setup",async()=>{
  const ui=render(<AttachPanel threadId="thr_successor" call={async()=>({ok:true,candidates:[],message:"Read registry"})} onChanged={()=>{}}/>);
  try{fireEvent.click(ui.getByRole("button",{name:"Find registered loops"}));await ui.findByText(/Register the existing loop with the CLI first/);assert.equal(ui.queryByRole("button",{name:"Attach existing loop"}),null);}finally{cleanup();}
});

test("no request carries an undefined value, which BB's RPC layer refuses before sending",async()=>{
  const seen:Record<string,unknown>[]=[];
  const call=async(input:Record<string,unknown>):Promise<AttachResult>=>{
    seen.push(input);
    if(input.action==="list")return {ok:true,message:"Choose",candidates:[{registryId:id,loop:"example-loop"}]};
    if(input.action==="preview")return {ok:true,message:"Preview existing loop",ticket:"example-ticket"};
    return {ok:true,message:"done"};
  };
  const ui=render(<AttachPanel threadId="thr_example" call={call as never} onChanged={()=>{}}/>);
  try{
    fireEvent.click(ui.getByRole("button",{name:"Find registered loops"}));await ui.findByLabelText("Registered loop");
    fireEvent.change(ui.getByLabelText("Registered loop"),{target:{value:id}});
    fireEvent.click(ui.getByRole("button",{name:"Check attachment status"}));await ui.findByText("done");
    fireEvent.click(ui.getByRole("button",{name:"Preview attachment"}));await ui.findByText("Preview existing loop");
    fireEvent.click(ui.getByRole("button",{name:"Attach existing loop"}));await ui.findByText("done");
    assert.deepEqual(seen.map(s=>s.action),["list","inspect","preview","attach"]);
    for(const s of seen)assert.deepEqual(JSON.parse(JSON.stringify(s)),s,"JSON round trip changes nothing, so there is no undefined");
    assert.ok(!("ticket" in seen[1]!)); assert.equal(seen[3]!.ticket,"example-ticket");
  }finally{cleanup();}
});

test("the attach list shows shown names, a plain label for a loop that cannot be read, and IDs only in the details of the chosen loop",async()=>{
  const other="loop_fedcba9876543210fedcba9876543210", broken="loop_00000000000000000000000000000000";
  const candidates=[{registryId:id,loop:"example-loop-oldprovider-2",displayName:"Example Notes"},{registryId:other,loop:"example-plain"},{registryId:broken,loop:"example-broken",unreadable:true as const}];
  const ui=render(<AttachPanel threadId="thr_successor" call={async()=>({ok:true,message:"Choose",candidates})} onChanged={()=>{}}/>);
  try{
    fireEvent.click(ui.getByRole("button",{name:"Find registered loops"}));
    await ui.findByLabelText("Registered loop");
    assert.deepEqual([...ui.container.querySelectorAll("option")].map(o=>o.textContent),["Choose a loop","Example Notes","example-plain","A loop that cannot be read"]);
    assert.equal(ui.container.querySelector("details"),null);
    fireEvent.change(ui.getByLabelText("Registered loop"),{target:{value:broken}});
    const details=ui.container.querySelector("details")!;
    assert.equal(details.open,false);assert.equal(details.textContent,`DetailsLoop ID: example-brokenRegistration: ${broken}`);
    fireEvent.change(ui.getByLabelText("Registered loop"),{target:{value:id}});
    assert.equal(ui.container.querySelector("details")!.textContent,`DetailsLoop ID: example-loop-oldprovider-2Registration: ${id}`);
  }finally{cleanup();}
});

test("attach list entries that would read the same are told apart by their registration",async()=>{
  const a="loop_aaaaaaaa000000000000000000000001", b="loop_bbbbbbbb000000000000000000000002", c="loop_cccccccc000000000000000000000003", d="loop_dddddddd000000000000000000000004", e="loop_eeeeeeee000000000000000000000005", twin="loop_eeeeeeee000000000000000000000006";
  const candidates=[{registryId:a,loop:"example-broken",unreadable:true as const},{registryId:b,loop:"example-other",unreadable:true as const},{registryId:c,loop:"example-loop"},{registryId:d,loop:"example-loop"},{registryId:e,loop:"example-notes",displayName:"Example Notes"},{registryId:twin,loop:"example-notes",displayName:"Example Notes"},{registryId:id,loop:"example-alone",displayName:"Example Alone"}];
  const ui=render(<AttachPanel threadId="thr_successor" call={async()=>({ok:true,message:"Choose",candidates})} onChanged={()=>{}}/>);
  try{
    fireEvent.click(ui.getByRole("button",{name:"Find registered loops"}));
    await ui.findByLabelText("Registered loop");
    const labels=[...ui.container.querySelectorAll("option")].slice(1).map(o=>o.textContent);
    assert.deepEqual(labels,["A loop that cannot be read · registration aaaaaaaa","A loop that cannot be read · registration bbbbbbbb","example-loop · registration cccccccc","example-loop · registration dddddddd",`Example Notes · registration ${e}`,`Example Notes · registration ${twin}`,"Example Alone"]);
    assert.equal(new Set(labels).size,labels.length);
  }finally{cleanup();}
});
