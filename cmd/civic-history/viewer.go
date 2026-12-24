package main

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
)

// Keep report bytes in a JSON script element. html/template encodes the
// RawMessage in JavaScript context, including HTML-sensitive characters.
// Every publisher string in the viewer goes through textContent or value.
func renderViewer(w io.Writer, report []byte) error {
	var input struct {
		Datasets []struct{} `json:"datasets"`
	}
	if err := json.Unmarshal(report, &input); err != nil {
		return fmt.Errorf("decode history report: %w", err)
	}
	if input.Datasets == nil {
		return fmt.Errorf("expected a history report with a datasets array")
	}
	return viewerTemplate.Execute(w, json.RawMessage(report))
}

var viewerTemplate = template.Must(template.New("history").Parse(`<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>Historical coverage · Civic Data MCP</title>
<style>
*{box-sizing:border-box}
body{max-width:1480px;margin:auto;padding:24px;color:#1b3037;background:#fbfcfa;font:15px/1.45 system-ui,sans-serif;font-variant-numeric:tabular-nums}
header,form,nav,.line{display:flex;gap:14px;align-items:baseline;flex-wrap:wrap}
header,.line{justify-content:space-between}
h1,h2,h3,p{margin:0 0 10px}h1{font-size:26px;letter-spacing:-.7px}h2{font-size:19px;line-height:1.3}h3{font-size:16px;margin-top:18px}
small,label,summary,#count{font-size:13px;color:#465f66}
input,select,button,textarea{font:inherit;color:inherit;min-width:0}
label{max-width:100%}label:first-child{flex:1}
input,select,textarea{width:100%;padding:8px;border:1px solid #aac2c3;background:white;border-radius:4px}
form{align-items:end;margin:15px 0}
button,summary{cursor:pointer}button{border:0;background:none;color:#006756;font-weight:600;padding:8px 0}
:focus-visible{outline:2px solid #00735f;outline-offset:-2px}
main{display:grid;grid-template-columns: minmax(0, .85fr) minmax(0, 1.15fr);border-top:1px solid #cbd9d8;margin-top:8px}
section,article{overflow:auto;max-height:calc(100vh - 220px);min-height:320px;overflow-wrap:anywhere}
article{padding:18px 22px;background:#f0f5f3;border-left:1px solid #d6e0de}
section button{width:100%;display:block;text-align:left;color:inherit;border-bottom:1px solid #dce5e4;padding:12px}
section small{display:block;font-weight:400;margin:4px 0}
section button:hover{background:#edf5f2}section [aria-pressed=true]{background:#e1f1ed;box-shadow:inset 3px 0 #00735f}
nav{border-bottom:1px solid #c3d6d3;margin-bottom:12px}nav [aria-pressed=true]{color:#102a31;border-bottom:3px solid #00735f}
#copy{background:#006756;color:white;padding:8px 12px;border-radius:4px}
textarea{height:150px;font:12px/1.5 ui-monospace,monospace}
table{width:100%;border-collapse:collapse;margin-bottom:12px}
th,td{padding:6px 4px;border-bottom:1px solid #d9e3df;text-align:right}
th:first-child,td:first-child{text-align:left}th{font-size:13px;color:#465f66}
details{margin:10px 0}summary{font-weight:600;padding:4px 0}
blockquote{border-left:3px solid #a17228;padding-left:12px;color:#69490c;margin:12px 0;font-size:14px}
progress{width:100%;height:8px;display:block;accent-color:#00735f}
@media(max-width:760px){body{padding:14px}label:first-child{flex-basis:100%}main{display:block}
section{min-height:0;max-height:32vh}article{min-height:0;max-height:none;padding:14px;border:0;border-top:2px solid #adbfbc}}
@media(prefers-reduced-motion:no-preference){button{transition:background .15s ease}}
</style>
<header><h1>Historical coverage</h1><small id="meta"></small></header>
<p id="summary"></p>
<form role="search">
<label>Search<input id="search" type="search" placeholder="Dataset, ID, year, municipality or district"></label>
<label>Portal<select id="portal"><option value="">All portals</option></select></label>
<label>Coverage<select id="status"><option value="">All statuses</option></select></label>
<label>Primary resource<select id="primary"><option value="">All</option><option value="partial">Partial</option><option value="complete">Complete</option></select></label>
<button type="reset">Clear</button></form>
<div id="count" role="status"></div>
<main><section id="list" aria-label="Samples"></section><article id="detail" aria-label="Sample details"></article></main>
<script id="report" type="application/json">{{.}}</script>
<script>
"use strict";
const $=id=>document.getElementById(id), report=JSON.parse($("report").textContent);
const data=report.datasets, list=$("list"), detail=$("detail");
const search=$("search"), portal=$("portal"), status=$("status"), primary=$("primary");
const fmt=n=>typeof n==="number"?n.toLocaleString("en"):n??"—";
const label=x=>String(x||"unknown").replaceAll("_"," ");
const norm=x=>String(x).toLowerCase().normalize("NFD").replace(/[\u0300-\u036f]/g,"");
const title=x=>x.coverage.scope.title||x.coverage.scope.dataset_id;
const towns=x=>x.coverage.territories||[], years=x=>Object.entries(x.years||{}).sort();
const span=x=>x.start&&x.end?x.start+" → "+x.end:"—";
const total=(xs,key)=>xs.reduce((sum,x)=>sum+(x[key]||0),0);
const areas=new Map(data.flatMap(x=>towns(x).map(t=>[t.code,t.name])));
function add(parent,tag,text){
  const n=document.createElement(tag); n.textContent=text??""; parent.append(n); return n;
}
function table(parent,headers,rows){
  const grid=add(parent,"table"), head=add(grid,"tr");
  for(const key of headers)add(head,"th",key);
  for(const row of rows){
    const tr=add(grid,"tr");
    for(const v of row)add(tr,"td",fmt(v));
  }
}
function fold(parent,text){
  const panel=add(parent,"details");add(panel,"summary",text);return panel;
}
function overview(out,x){
  const c=x.coverage, b=x.baseline;
  table(out,["Sample","Original","History"],[
    ["Rows",b.rows,c.scope.rows],["Eligible rows",b.eligible_rows,c.eligible_rows],
    ["Time buckets",b.buckets,Object.keys(c.buckets||{}).length],
    ["Municipalities",b.municipalities,towns(x).length]]);
  add(out,"p","Primary resource · "+fmt(x.primary_rows)+" / "+fmt(x.primary_total)+" rows · "+(x.primary_complete?"complete":"partial"));
  add(out,"p",fmt(x.sampled_rows)+" sampled rows · "+fmt(x.duplicates)+" duplicates · "+fmt(x.resources)+" resources");
  add(out,"small","These counts describe captured rows. A complete primary resource can be one of several editions.");
  const warnings=new Set([...(c.review?.cautions||[]),...(x.cautions||[])]);
  for(const text of warnings)add(out,"blockquote",text);
  const excluded=Object.entries(c.excluded||{});
  if(excluded.length)table(out,["Reason for exclusion","Rows"],excluded.map(([k,n])=>[label(k),n]));
  const panel=fold(out,"Identifiers and fields");
  for(const [k,v] of [["Dataset",c.scope.dataset_id],["Original sample",x.base_sample_id],["History",x.history_id],
    ["Time fields",c.review?.time_fields?.join(", ")],["Municipal tables",report.territory_table_ids.join(", ")],
    ["District table",report.district_table_id]])add(panel,"p",k+" · "+fmt(v));
}
function periods(out,x){
  const c=x.coverage, annual=years(x), months=new Map();
  for(const [k,n] of Object.entries(c.buckets||{})){
    if(!/^\d{4}-\d{2}/.test(k))continue;
    const m=k.slice(0,7);months.set(m,(months.get(m)||0)+n);
  }
  add(out,"p",fmt(annual.length)+" observed years · "+fmt(months.size)+" observed months");
  add(out,"small","Eligible rows only. Gaps between labels may reflect sampling. Annual records have no monthly breakdown.");
  if(!annual.length)return;
  const max=annual.reduce((m,[,n])=>Math.max(m,n),1);
  add(out,"h3","Rows by year");
  for(const [year,n] of annual){
    const line=add(out,"div");line.className="line";
    add(line,"span",year);add(line,"strong",fmt(n));
    const bar=add(out,"progress");bar.max=max;bar.value=n;
    bar.setAttribute("aria-label",year+" · "+fmt(n)+" eligible rows");
  }
  if(months.size)table(fold(out,"Monthly totals"),["Month","Eligible rows"],[...months].sort());
  if(c.grain==="day"||c.grain==="hour"){
    const d=fold(out,"All observed "+c.grain+"s");
    d.ontoggle=()=>{
      if(!d.open)return;
      d.ontoggle=null;
      table(d,["Period","Eligible rows"],Object.entries(c.buckets||{}).sort());
    };
  }
}
function places(out,x){
  const districts=x.districts||[], hits=x.intersection_codes||[];
  add(out,"p",fmt(towns(x).length)+" municipalities · "+fmt(districts.length)+" Barcelona districts with eligible rows");
  const rows=xs=>xs.map(t=>[t.name,t.code,t.rows]);
  if(districts.length)table(out,["Barcelona district","Code","Rows"],rows(districts));
  if(towns(x).length)table(out,["Municipality","Code","Rows"],rows(towns(x)));
  if(hits.length){
    add(out,"h3","Boundary intersections");
    add(out,"p","An intersection alone does not establish containment in a single municipality.");
    add(out,"p",hits.map(k=>areas.has(k)?areas.get(k)+" ("+k+")":k).join(", "));
  }
}
function pages(out,x){
  add(out,"p","Counts apply to each page. The same source row can occur on several pages.");
  for(const [i,p] of (x.pages||[]).entries()){
    const q=p.query, s=p.source;
    const d=fold(out,[i+1,label(q.order),"offset "+fmt(q.offset),fmt(p.rows)+" rows",p.resource_name].filter(Boolean).join(" · "));
    table(d,["Page","Value"],[["Limit",q.limit],["Added rows",p.added],["Eligible rows",p.eligible_rows],
      ["Municipalities",p.municipalities],["Districts",p.districts],["Period (end exclusive)",span(p)]]);
    if(q.resource_id)add(d,"p","Resource ID · "+q.resource_id);
    add(d,"p",s.access_date+" · "+fmt(s.bytes)+" bytes");
    add(d,"p",s.url);add(d,"p","SHA-256 · "+s.sha256);
  }
}
function plan(out,x){
  add(out,"p","Run plan_portal_join with this JSON and the same local store to inspect one sample.");
  const btn=add(out,"button","Copy plan JSON");btn.id="copy";
  const box=add(out,"textarea");box.readOnly=true;box.setAttribute("aria-label","plan_portal_join JSON");
  box.value=JSON.stringify({left_sample_id:x.history_id,territory_table_ids:report.territory_table_ids,timezone:report.timezone},null,2);
  btn.onclick=async()=>{
    try{await navigator.clipboard.writeText(box.value);btn.textContent="Copied"}
    catch{box.focus();box.select();btn.textContent="Selected · press Ctrl+C or ⌘C"}
  };
}
let tab="Summary";
function inspect(x){
  const c=x.coverage;
  detail.replaceChildren();detail.scrollTop=0;
  add(detail,"small",[c.scope.portal,label(c.status),c.grain,span(c)].filter(Boolean).join(" · "));
  add(detail,"h2",title(x));
  const nav=add(detail,"nav"), out=add(detail,"div");
  const buttons=new Map();
  for(const [name,fn] of Object.entries({Summary:overview,Periods:periods,Places:places,Pages:pages,Plan:plan})){
    const btn=add(nav,"button",name==="Pages"?name+" ("+(x.pages||[]).length+")":name);
    buttons.set(name,btn);
    btn.onclick=()=>{
      tab=name;
      for(const [key,b] of buttons)b.setAttribute("aria-pressed",String(key===tab));
      out.replaceChildren();fn(out,x);
    };
  }
  buttons.get(tab).click();
}
const index=data.map(x=>norm([title(x),x.history_id,x.base_sample_id,x.coverage.scope.dataset_id,x.coverage.scope.portal,
  Object.keys(x.years||{}),[...towns(x),...(x.districts||[])].map(t=>[t.name,t.code]),x.intersection_codes,
  (x.pages||[]).map(p=>[p.resource_name,p.query.resource_id])]));
function render(){
  const terms=norm(search.value).trim().split(/\s+/);
  list.replaceChildren();detail.replaceChildren();list.scrollTop=0;
  let active,count=0;
  data.forEach((x,i)=>{
    const c=x.coverage;
    if(portal.value&&portal.value!==c.scope.portal||status.value&&status.value!==c.status)return;
    if(primary.value&&primary.value!==(x.primary_complete?"complete":"partial"))return;
    if(!terms.every(t=>index[i].includes(t)))return;
    const btn=add(list,"button",title(x));count++;
    btn.setAttribute("aria-pressed","false");
    add(btn,"small",[c.scope.portal,label(c.status),fmt(c.eligible_rows)+" eligible",fmt(years(x).length)+" years",fmt(towns(x).length)+" municipalities"].join(" · "));
    btn.onclick=()=>{
      active?.setAttribute("aria-pressed","false");active=btn;btn.setAttribute("aria-pressed","true");inspect(x);
    };
    if(!active)btn.click();
  });
  $("count").textContent=count+" of "+data.length+" samples · period ends are exclusive";
  if(!count)add(detail,"p","No results. Clear filters to broaden the search.");
}
for(const [select,values] of [[portal,data.map(x=>x.coverage.scope.portal)],[status,data.map(x=>x.coverage.status)]]){
  for(const v of [...new Set(values)].sort())select.add(new Option(label(v),v));
}
$("meta").textContent=["Civic Data MCP",report.version,report.timezone].filter(Boolean).join(" · ");
$("summary").textContent=fmt(data.length)+" datasets · "+fmt(total(data,"sampled_rows"))+" sampled rows · "+
  fmt(total(data.map(x=>x.coverage),"eligible_rows"))+" eligible rows";
search.oninput=portal.onchange=status.onchange=primary.onchange=render;
search.form.onsubmit=e=>e.preventDefault();
search.form.onreset=e=>{e.preventDefault();search.value=portal.value=status.value=primary.value="";render()};
render();
</script></html>`))
