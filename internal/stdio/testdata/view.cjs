// Optional browser smoke test. Requires a local Playwright and Chromium.
const {chromium}=require("playwright");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");

(async()=>{
  const browser=await chromium.launch({executablePath:process.env.CHROMIUM || undefined});
  try {
    const page=await browser.newPage({viewport:{width:620,height:680}});
    page.setDefaultTimeout(5000);
    const errors=[];
    page.on("pageerror",err=>errors.push(err.message));
    page.on("request",r=>errors.push("unexpected network request "+r.resourceType()));
    await page.route("**/*",route=>route.abort());
    await page.setContent('<style>body{margin:0}iframe{border:0;width:100%;height:630px}</style><iframe sandbox="allow-scripts"></iframe>');
    await page.evaluate(html=>{
      const iframe=document.querySelector("iframe");
      window.send=(method,params)=>iframe.contentWindow.postMessage({jsonrpc:"2.0",method,params},"*");
      window.addEventListener("message",e=>{
        if(e.source!==iframe.contentWindow)return;
        if(e.data.method==="ui/initialize"){
          e.source.postMessage({jsonrpc:"2.0",id:e.data.id,result:{protocolVersion:"2026-01-26",hostInfo:{name:"QA",version:"1"},hostCapabilities:{},hostContext:{}}},"*");
        }
        if(e.data.method==="ui/notifications/initialized")window.ready=true;
        if(e.data.method==="ui/notifications/size-changed")window.lastHeight=e.data.params.height;
      });
      iframe.srcdoc=html;
    },fs.readFileSync(path.join(__dirname,"../app.html"),"utf8"));
    await page.waitForFunction(()=>window.ready&&window.lastHeight>0);
    const frame=page.frameLocator("iframe");
    const detail=frame.locator("#detail");
    const send=(data)=>page.evaluate(data=>{
      window.send("ui/notifications/tool-input",{arguments:{}});
      window.send("ui/notifications/tool-result",{structuredContent:data});
    },data);

    const map={type:"FeatureCollection",city:"City",matched:7,features:[
      {id:"1",geometry:{type:"Point",coordinates:[2.15,41.4]},properties:{name:"<svg/onload=alert(1)>"}},
      {id:"2",geometry:{type:"LineString",coordinates:[[2.14,41.4],[2.13,41.39]]}},
      {id:"3",geometry:{type:"MultiPolygon",coordinates:[[[[2.15,41.39],[2.16,41.398],[2.15,41.4],[2.15,41.39]]]]}}
    ]};
    await send(map);
    await frame.getByText("3 of 7 matches").waitFor();
    assert.match(await detail.textContent(),/<svg\/onload/);
    assert.equal(await frame.locator("svg").count(),1);
    const points=frame.locator("svg.map circle");
    const before=await points.getAttribute("cx");
    await frame.getByRole("button",{name:"Zoom in"}).click();
    assert.notEqual(await points.getAttribute("cx"),before);
    await frame.getByRole("button",{name:"Fit features"}).click();
    assert.equal(await points.getAttribute("cx"),before);
    await frame.getByLabel("Select feature").selectOption({value:"2"});
    assert.match(await detail.textContent(),/MultiPolygon/);

    await send({rows:[{period:"2025-01",value:0,rows:4},{period:"2025-02",value:null,rows:0,gap:true},{period:"2025-03",value:-2,rows:4,anomaly:true}],total_rows:3});
    await frame.getByText("3 of 3 rows").waitFor();
    assert.equal(await points.count(),0);
    await frame.getByLabel("Select row").selectOption({value:"1"});
    assert.match(await detail.textContent(),/Missing · Gap/);
    await frame.getByRole("button",{name:"Switch lines and bars"}).click();
    await frame.locator('[data-i="2"]').click();
    assert.match(await detail.textContent(),/-2 · Anomaly/);
    const anomalies=frame.locator('svg [fill="var(--accent)"]');
    assert.equal(await anomalies.count(),1);
    assert.match(await frame.locator("#hint").textContent(),/anomalies/);
    await frame.getByLabel("Measure").selectOption({label:"rows"});
    assert.match(await detail.textContent(),/2025-03 · rows  4$/);
    assert.doesNotMatch(await frame.locator("#hint").textContent(),/anomalies/);
    assert.equal(await anomalies.count(),0);
    await send({groups:[{key:["01"],rows:3,numeric:{sum:"0.30000000000000003"}}],request:{value:"input"}});
    await frame.getByText("1 of 1 groups").waitFor();
    await frame.getByLabel("Measure").selectOption({label:"sum"});
    assert.match(await detail.textContent(),/0\.30000000000000003/);
    await send({rows:[{group:["town"],mean:3,median:2,percentiles:[{percentile:75,value:5}]}]});
    await frame.getByText("1 of 1 rows").waitFor();
    await frame.getByLabel("Measure").selectOption({label:"P75"});
    assert.match(await detail.textContent(),/P75  5/);
    await send({rows:[{group:["A"],baseline:3,comparison:2,difference:-1,percent_change:-33.33}]});
    await frame.getByText(/difference/).last().waitFor();
    assert.match(await detail.textContent(),/difference  -1/);
    await send({rows:[{label:"2025",cells:[{column:"North",value:12},{column:"South",value:null}]}]});
    await frame.getByText(/North/).last().waitFor();
    await frame.getByLabel("Measure").selectOption({label:"South"});
    assert.match(await detail.textContent(),/Missing/);
    await send({rows:[]});
    await frame.getByText("No rows on this page").waitFor();
    await page.setViewportSize({width:320,height:680});
    await send({result:map,status:"completed",answer_text:"Map"});
    await frame.getByText("3 of 7 matches").waitFor();
    assert.ok(await frame.locator("body").evaluate(b=>b.scrollWidth<=b.clientWidth));
    for(const file of process.argv.slice(2)){
      const result=JSON.parse(fs.readFileSync(file,"utf8"));
      const view=result.geojson??result;
      const map=Array.isArray(view.features);
      const n=(view.features??view.groups??view.rows).length;
      await send({rows:[]});
      await frame.getByText("No rows on this page").waitFor();
      await send(result);
      if(result.request?.geometry==="walk_catchments")await frame.getByText(/Approximate walking areas/).waitFor();
      await frame.locator("svg").first().waitFor();
      const options=frame.getByLabel(map?"Select feature":"Select row").locator("option");
      assert.equal(await options.count(),Math.min(n,map?100:20));
      assert.ok(await frame.locator("body").evaluate(b=>b.scrollWidth<=b.clientWidth));
      console.log("Verified",n,map?"features":"rows");
    }
    assert.deepEqual(errors,[]);
    console.log("MCP view protocol, map, charts, missing values, mobile and network checks passed");
  } finally {await browser.close()}
})().catch(err=>{console.error(err);process.exitCode=1});
