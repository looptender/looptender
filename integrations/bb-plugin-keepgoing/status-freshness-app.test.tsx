import {test} from 'node:test';
import assert from 'node:assert/strict';
import {JSDOM} from 'jsdom';
const dom=new JSDOM('<html><body></body></html>',{url:'https://example.com',pretendToBeVisual:true});
Object.assign(globalThis,{window:dom.window,document:dom.window.document,HTMLElement:dom.window.HTMLElement,IS_REACT_ACT_ENVIRONMENT:true});Object.defineProperty(globalThis,'navigator',{value:dom.window.navigator,configurable:true});
const {cleanup,waitFor,act}=await import('@testing-library/react');
const {loadPluginApp,renderSlot}=await import('@get-bb/plugin-sdk/testing/app');
const app=await loadPluginApp(()=>import('./app.tsx'));
const row=(loop='example',host='host_a')=>({loop,configPath:'/private/example/looptender.yaml',managedId:'setup_example',managedHostId:host,managedThreadId:'thr_freshness',controlState:'enabled',note:null,target:'primary',supervising:true,lastState:null,lastWakeAt:null,checkedAt:null,handoffs:0,fallbacks:null,details:{readAt:'2026-01-01T00:00:00Z',completed:false,targetThread:'thr_freshness',targetAdapter:'bb',targetConfigured:true,runtime:null,daemon:null,lastCheck:null,disk:{level:'low',message:'Earlier low report'}}});
test('actual card refreshes on return bursts and changed events, retains exact remote rows on partial failure with controls refused',async()=>{
 let phase=0,calls=0;const ui=renderSlot(app.threadContextCardRows[0]!,{threadId:'thr_freshness',projectId:'proj_example',environment:null},{rpc:{forThread:()=>{calls++;return phase===0?{loops:[row()],errors:[]}:{loops:[row('replacement','host_b')],errors:['PRIVATE MISSING']};}}});
 try{
 await ui.findByText('looptender: enabled');assert.match(ui.getByRole('status',{name:'Status freshness'}).textContent!,/last complete read/);assert.ok(ui.getByText(/State-volume disk: unverified; previously reported low/));
 phase=1;await act(async()=>{for(let i=0;i<10;i++){window.dispatchEvent(new dom.window.Event('focus'));window.dispatchEvent(new dom.window.Event('pageshow'));}});
 await ui.findByRole('alert');assert.equal(calls,2);assert.equal(ui.getAllByText(/previous snapshot/).length,2);assert.equal(ui.queryByRole('button',{name:/Pause/}),null);assert.ok(!ui.container.textContent!.includes('PRIVATE'));assert.equal(ui.getAllByText(/Loop snapshot read:/).length,2);
 await ui.behavior.emitRealtime('changed',{});await waitFor(()=>assert.equal(calls,3));
 }finally{ui.lifecycle.unmount();cleanup();}
 const before=calls;await act(async()=>{window.dispatchEvent(new dom.window.Event('focus'));await new Promise(r=>setTimeout(r,300));});assert.equal(calls,before);
});
test('actual cache shares card and banner fetch and disposes/remounts without a stale write',async()=>{
 let release!:(v:unknown)=>void,calls=0;
 const rpc={forThread:()=>{calls++;return calls===1?new Promise(resolve=>release=resolve):{loops:[row('fresh')],errors:[]};}};
 const props={threadId:'thr_dispose_freshness',projectId:'proj_example',environment:null};let ui=renderSlot(app.threadContextCardRows[0]!,props,{rpc});
 const banner=renderSlot({component:app.threadContextSegments[0]!.summary},{...props,segments:[],isExpanded:false,onToggle(){}},{rpc});
 await waitFor(()=>assert.equal(calls,1));await act(async()=>{await Promise.resolve();});assert.equal(calls,1);banner.lifecycle.unmount();ui.lifecycle.unmount();cleanup();ui=renderSlot(app.threadContextCardRows[0]!,props,{rpc});
 try{await act(async()=>{release({loops:[row('old')],errors:[]});});await ui.findByText('looptender: enabled');assert.equal(calls,2);assert.ok(!ui.container.textContent?.includes('Loop old'));}finally{ui.lifecycle.unmount();cleanup();}
});

test('actual focus return requests status again without waiting for polling',async()=>{
 let calls=0;const ui=renderSlot(app.threadContextCardRows[0]!,{threadId:'thr_example_focus',projectId:'proj_example',environment:null},{rpc:{forThread:()=>{calls++;return {loops:[row()],errors:[]};}}});
 try{await ui.findByText('looptender: enabled');assert.equal(calls,1);await act(async()=>{window.dispatchEvent(new dom.window.Event('focus'));});await waitFor(()=>assert.equal(calls,2));}finally{ui.lifecycle.unmount();cleanup();}
});
test('actual card unmount before queued read cannot begin RPC',async()=>{
 let calls=0;const ui=renderSlot(app.threadContextCardRows[0]!,{threadId:'thr_unmount_before_read',projectId:'proj_example',environment:null},{rpc:{forThread:()=>{calls++;return {loops:[],errors:[]};}}});
 ui.lifecycle.unmount();cleanup();await act(async()=>{for(let n=0;n<40;n++)await Promise.resolve();});assert.equal(calls,0);
});
