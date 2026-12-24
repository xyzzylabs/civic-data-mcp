"""Render a coverage report as a standalone offline explorer."""

import argparse
import json
from pathlib import Path


PAGE = r"""<!doctype html>
<html lang="en"><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>Coverage · Civic Data MCP</title>
<style>
*{box-sizing:border-box}
body{margin:0 auto;padding:24px;max-width:1500px;color:#192f34;background:#fbfcfa;font:15px/1.45 system-ui,sans-serif;font-variant-numeric:tabular-nums}
h1,h2,p{margin:0 0 10px}h1{font-size:26px;letter-spacing:-.7px}h2{font-size:18px;line-height:1.35}
small,label,summary,#count{color:#49616a;font-size:13px}header{display:flex;justify-content:space-between;align-items:baseline;gap:12px;flex-wrap:wrap}
nav{display:flex;gap:20px;margin-top:18px;border-bottom:1px solid #cbd9d8}
input,select,button,textarea{font:inherit;color:inherit;min-width:0}
input,select,textarea{width:100%;border:1px solid #b1c6c6;background:white;padding:8px;border-radius:4px}
button,summary{cursor:pointer}button{border:0;background:none;color:#006756;padding:8px 0;font-weight:600}
nav [aria-pressed=true]{color:#102a31;border-bottom:3px solid #00735f}
:focus-visible{outline:2px solid #00735f;outline-offset:-2px}
form{display:flex;align-items:end;gap:12px;margin:15px 0}
label:first-child{flex:1}#count{margin-bottom:6px}
main{display:grid;grid-template-columns:1.25fr 1fr;border-top:1px solid #cbd9d8}
section,aside{min-width:0;max-height:calc(100vh - 255px);min-height:320px;overflow:auto;overflow-wrap:anywhere}
aside button{display:block;text-align:left}aside{padding:18px 22px;background:#f0f5f3;border-left:1px solid #d6e0de}
section button{width:100%;text-align:left;color:inherit;border-bottom:1px solid #dce5e4;padding:12px;display:grid;grid-template-columns:1fr auto;gap:3px 14px;align-items:center}
section button:hover{background:#eef6f4}section [aria-pressed=true]{background:#e1f1ed;box-shadow:inset 3px 0 #00735f}
section small{font-weight:400;grid-column:1/-1}
strong{font-size:13px;color:#006756;text-align:right}progress{width:100%;height:8px;accent-color:#00735f}
dl{display:grid;grid-template-columns:1fr 1.4fr;margin:12px 0;gap:5px 15px}
dt{color:#49616a}dd{margin:0;text-align:right}
details{margin:12px 0}summary{font-weight:600;padding:3px 0}
blockquote{border-left:3px solid #a17228;padding-left:12px;margin:12px 0;color:#69490c;font-size:14px}
textarea{height:185px;font:12px/1.5 ui-monospace,monospace}
#copy{background:#006756;color:white;padding:8px 14px;border-radius:4px;margin:10px 0}
@media(max-width:750px){
body{padding:14px}form{flex-wrap:wrap}label:first-child{flex-basis:100%}label{max-width:100%}
main{display:block}section{min-height:0;max-height:34vh}aside{max-height:none;min-height:0;padding:16px;border:0;border-top:2px solid #a9bfba}}
@media(prefers-reduced-motion:no-preference){button{transition:background .15s ease}}
</style>
<header><h1>Coverage explorer</h1><small id="meta"></small></header>
<p id="summary"></p>
<nav aria-label="View"><button id="samples">Samples</button><button id="pairs">Matched pairs</button><button id="unmatched">Unmatched pairs</button></nav>
<form role="search">
<label>Search<input id="search" type="search" placeholder="Dataset, ID, municipality or period"></label>
<label>Portal<select id="portal"></select></label>
<label id="label">Status<select id="status"></select></label>
<button type="reset">Clear</button>
</form>
<div id="count" role="status"></div>
<main><section id="list" aria-label="Results"></section><aside id="detail" aria-label="Selected result"></aside></main>
<details><summary>Local evidence IDs</summary><small id="ids" style="overflow-wrap:anywhere"></small></details>
<script type="application/json" id="report">REPORT_JSON</script>
<script>
"use strict";
const $=id=>document.getElementById(id), data=JSON.parse($("report").textContent);
const samples=data.coverage||[], pairs=(data.pairs||[]).filter(p=>p.status==="matched" && p.best);
const unmatched=(data.pairs||[]).filter(p=>p.status!=="matched");
const lists={samples,pairs,unmatched};
const reasons=new Map([
  ["needs_review",["Review required","At least one sample needs a field review before its period or location can be used."]],
  ["no_eligible_rows",["No eligible rows","At least one sample has no rows with a usable period and a location inside a single municipality."]],
  ["insufficient_precision",["Time precision too low","At least one sample cannot support the requested time interval."]],
  ["no_common_time",["Different periods","The samples share municipalities, but their eligible rows cover different periods."]],
  ["no_common_territory",["Different municipalities","The samples share periods, but their eligible rows cover different municipalities."]],
  ["no_common_time_or_territory",["Different periods and places","The eligible rows share neither a period nor a municipality."]],
  ["no_joint_support",["No shared place at the same time","The samples have periods and municipalities in common, but those periods occur in different municipalities."]],
  ["no_spatial_match",["No nearby match","Both samples have rows in the same municipality and period. No pair satisfies the point distance or geometry intersection rule."]]
]);
const townNames=new Map(samples.flatMap(s=>(s.territories||[]).map(t=>[t.code,t.name])));
const byID=new Map(samples.map(s=>[s.scope.sample_id,s])), fmt=n=>typeof n==="number"?n.toLocaleString("en"):n??"—";
const sides=p=>[byID.get(p.left_sample_id),byID.get(p.right_sample_id)].filter(Boolean);
const title=s=>s.scope.title||s.scope.dataset_id;
const norm=x=>String(x).toLowerCase().normalize("NFD").replace(/[\u0300-\u036f]/g,"");
const label=x=>String(x||"unknown").replaceAll("_"," ");
const reason=x=>reasons.get(x.status)?.[0]||label(x.status);
const range=x=>[x.start,x.end].filter(Boolean).join(" → ")||"—";
function add(parent,tag,text){
  const n=document.createElement(tag); n.textContent=text??""; parent.append(n); return n;
}
function facts(parent,entries){
  const list=add(parent,"dl");
  for(const [k,v] of entries){add(list,"dt",k); add(list,"dd",fmt(v))}
}
function fold(parent,text){const d=add(parent,"details");add(d,"summary",text);return d}
function counts(title,entries){
  if(!entries.length)return;
  const panel=fold(detail,title+" · "+fmt(entries.length));
  panel.ontoggle=()=>{
    if(!panel.open)return;
    panel.ontoggle=null;
    facts(panel,entries);
  };
}
function warnings(parent,s){for(const c of s.review?.cautions||[])add(parent,"blockquote",c)}
const detail=$("detail");
function sample(s){
  const q=s.scope;
  add(detail,"small",q.portal+" · "+q.dataset_id);
  add(detail,"h2",title(s));
  add(detail,"p",label(s.status)+" · "+(q.complete_query?"Complete query":"Partial query"));
  const progress=add(detail,"progress"); progress.max=q.rows||1;progress.value=s.eligible_rows||0;
  progress.setAttribute("aria-label","Eligible rows");
  facts(detail,[["Eligible rows",fmt(s.eligible_rows)+" / "+fmt(q.rows)],["Publisher total",q.publisher_total],
    ["Parsed locations",s.space_rows],["Located in one municipality",s.located_rows],["Parsed times",s.time_rows],["Joint after review",s.joint_rows],
    ["Time fields",s.review?.time_fields?.join(", ")],["Granularity",s.grain],["Start inclusive",s.start],["End exclusive",s.end]]);
  warnings(detail,s);
  const excluded=Object.entries(s.excluded||{});
  if(excluded.length)facts(fold(detail,"Exclusions"),excluded.map(([k,v])=>[label(k),v]));
  const name=code=>townNames.has(code)?townNames.get(code)+" ("+code+")":code;
  add(detail,"small","Independent counts include rows even when the other field is unusable.");
  counts("Located rows by municipality",Object.entries(s.spatial_counts||{}).sort().map(([code,n])=>[name(code),n]));
  counts("Usable times by period",Object.entries(s.time_counts||{}).sort());
  counts("Eligible rows by municipality",(s.territories||[]).map(t=>[name(t.code),t.rows]));
  counts("Eligible rows by period",Object.entries(s.buckets||{}).sort());
  const refs=fold(detail,"Evidence");
  add(refs,"p","Sample ID · "+q.sample_id);
  for(const src of q.sample_sources||[])add(refs,"p",[src.access_date,src.url,"SHA-256 "+src.sha256].join(" · "));
  for(const key of ["pairs","unmatched"]){
    const n=lists[key].filter(p=>sides(p).includes(s)).length;
    if(n)add(detail,"button","Show "+$(key).textContent.toLowerCase()+" ("+n+") →").onclick=()=>view(key,q.sample_id);
  }
}
function pair(p){
  const b=p.best;
  if(b){
    add(detail,"small",p.verified?"Verified join":"Verification pending");
    add(detail,"h2",b.territory_name+" · "+b.territory_code);
  }else{
    add(detail,"h2",reason(p));
    add(detail,"p",reasons.get(p.status)?.[1]||label(p.status));
  }
  if(["needs_review","no_eligible_rows","insufficient_precision"].includes(p.status)){
    add(detail,"small","Overlap was not evaluated.");
  }else{
    const panel=b?fold(detail,"Overlap across eligible rows"):detail;
    facts(panel,[["Granularity",p.grain],["Shared periods",p.common_buckets],
      ["Shared municipalities",p.common_territories],["Shared municipality and period combinations",p.common_cells]]);
  }
  for(const s of sides(p)){
    add(detail,"button",title(s)+" ↗").onclick=()=>view("samples",s.scope.sample_id);
    add(detail,"small",[s.scope.portal,s.scope.complete_query?"complete query":"partial query",
      b?"":label(s.status),b?"":range(s)].filter(Boolean).join(" · "));
    if(!b && s.status==="no_eligible_rows")facts(detail,Object.entries(s.excluded||{}).map(([k,v])=>[label(k),v]));
    warnings(detail,s);
  }
  if(!b)return;
  facts(detail,[["Start inclusive",b.start],["End exclusive",b.end],["Granularity",p.grain],
    ["Matched buckets",b.matched_buckets],["Row pairs",b.total_pairs],["Options",p.options]]);
  if(!b.join)return;
  add(detail,"p","Use with join_portals in the same local store.");
  const btn=add(detail,"button","Copy join JSON");btn.id="copy";
  const box=add(detail,"textarea");box.readOnly=true;box.setAttribute("aria-label","join_portals JSON");
  box.value=JSON.stringify(b.join,null,2);
  btn.onclick=async()=>{
    try{await navigator.clipboard.writeText(box.value);btn.textContent="Copied"}
    catch{box.focus();box.select();btn.textContent="Selected · press Ctrl+C or ⌘C"}
  };
}
let mode="samples";
const search=$("search"), portal=$("portal"), status=$("status"), list=$("list");
const sampleIndex=new Map(samples.map(s=>[s,norm([title(s),s.scope.portal,s.scope.sample_id,s.scope.dataset_id,
  s.start,s.end,Object.keys(s.time_counts||{}),Object.keys(s.spatial_counts||{}).map(code=>[code,townNames.get(code)])])]));
function options(select,values){
  select.replaceChildren(new Option("All",""));
  for(const v of [...new Set(values)].sort())select.add(new Option(mode==="unmatched"?reason({status:v}):label(v),v));
}
function render(){
  const terms=norm(search.value).trim().split(/\s+/).filter(Boolean);
  list.replaceChildren();detail.replaceChildren();list.scrollTop=0;detail.scrollTop=0;
  const single=mode==="samples", matched=mode==="pairs", rows=lists[mode];
  const found=rows.filter(x=>{
    if(status.value && status.value!==(matched?x.grain:x.status))return false;
    const ss=single?[x]:sides(x);
    if(portal.value&&!ss.some(s=>s.scope.portal===portal.value))return false;
    if(!terms.length)return true;
    const b=x.best;
    const keys=b?[b.territory_name,b.territory_code,b.start,b.end,ss.map(s=>[title(s),s.scope.portal,s.scope.sample_id,s.scope.dataset_id])]:[];
    const text=norm([keys,x.grain,reason(x)]);
    return terms.every(t=>text.includes(t)||(!b&&ss.some(s=>sampleIndex.get(s).includes(t))));
  });
  let active,next=0;
  function batch(){
    for(const x of found.slice(next,next+80)){
      next++;
      const ss=single?[x]:sides(x), b=x.best;
      const btn=add(list,"button");btn.setAttribute("aria-pressed","false");
      add(btn,"span",ss.map(title).join(" × "));
      if(single)add(btn,"strong",fmt(x.eligible_rows)+" / "+fmt(x.scope.rows));
      if(b)add(btn,"strong",fmt(b.total_pairs)+" pairs");
      const info=single?[x.scope.portal,label(x.status),x.grain,range(x)]:
        b?[b.territory_name,x.verified?"verified":"pending",x.grain,range(b)]:[reason(x),x.grain];
      add(btn,"small",info.filter(Boolean).join(" · "));
      btn.onclick=()=>{
        active?.setAttribute("aria-pressed","false");active=btn;btn.setAttribute("aria-pressed","true");
        detail.replaceChildren();(single?sample:pair)(x);detail.scrollTop=0;
      };
      if(!active)btn.click();
    }
    if(next<found.length){
      const more=add(list,"button","Show more · "+fmt(found.length-next)+" remaining");
      more.onclick=()=>{more.remove();batch()};
    }
  }
  batch();
  $("count").textContent=fmt(found.length)+" of "+fmt(rows.length)+(single?" samples · eligible / sampled rows":
    matched?" matched dataset pairs · row pairs":" unmatched dataset pairs · search covers either sample");
  if(!found.length)add(detail,"p","No results. Clear filters to broaden the search.");
}
function view(key,term=""){
  mode=key;search.value=term;portal.value="";
  for(const tab of Object.keys(lists))$(tab).setAttribute("aria-pressed",String(tab===key));
  $("label").firstChild.textContent=key==="pairs"?"Granularity":key==="unmatched"?"Reason":"Status";
  options(status,lists[key].map(x=>key==="pairs"?x.grain:x.status).filter(Boolean));render();
}
for(const key of Object.keys(lists))$(key).onclick=()=>view(key);
$("meta").textContent="Civic Data MCP · "+data.timezone+" · "+fmt(data.pair_radius_m)+" m";
$("summary").textContent=fmt(samples.length)+" samples · "+fmt(pairs.length)+" matched and "+fmt(unmatched.length)+" unmatched dataset pairs. Counts reflect captured rows only. Period ends are exclusive.";
$("ids").textContent="Catalogue · "+data.catalog_id+" / Boundaries · "+(data.territory_table_ids||[]).join(", ");
options(portal,samples.map(s=>s.scope.portal));
search.oninput=portal.onchange=status.onchange=render;
search.form.onsubmit=e=>e.preventDefault();
search.form.onreset=e=>{e.preventDefault();view(mode)};
view("samples");
</script></html>
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("report", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    if args.report.resolve() == args.output.resolve():
        parser.error("Choose an output path distinct from the report.")
    report = json.loads(args.report.read_text(encoding="utf-8"))
    # HTML parses script end tags even in application/json elements.
    payload = json.dumps(report, ensure_ascii=True, allow_nan=False, separators=(",", ":"))
    args.output.write_text(PAGE.replace("REPORT_JSON", payload.replace("<", r"\u003c")), encoding="utf-8")


if __name__ == "__main__":
    main()
