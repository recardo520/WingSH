import test from "node:test";
import assert from "node:assert/strict";
import worker from "./worker.mjs";

const url = "https://download.example";
const base = "https://github.com/recardo520/WingSH/releases";
const path = "/download/v1.0.3/WingSH-1.0.3-macos-arm64.dmg";

test("only WingSH release paths may reach GitHub", async (t) => {
  t.mock.method(globalThis, "fetch", () => assert.fail("unexpected fetch"));
  for (const invalid of ["/", "/https://example.org", path+"?x=1", path+".exe",
    path.replace("/v1.0.3/", "/v1.0.4/"), path.replace("WingSH", "%2Fproxy")]) {
    assert.equal((await worker.fetch(new Request(url+invalid))).status, 404);
  }
  assert.equal((await worker.fetch(new Request(url+path,{method:"POST"}))).status,405);
});

test("stream only the intended file, without forwarding credentials", async (t) => {
  const target = "https://release-assets.githubusercontent.com/blob?sig=secret";
  const seen = [];
  t.mock.method(globalThis, "fetch", async (uri, opts) => {
    assert.equal(opts.redirect, "manual");
    assert.equal(new Headers(opts.headers).get("cookie"), null);
    seen.push(uri.href);
    return uri.href === base + path ? Response.redirect(target) :
      new Response("data",{headers:{"Content-Length":"4","Set-Cookie":"test"}});
  });
  const r = await worker.fetch(new Request(url+path,{headers:{Cookie:"test"}}));
  assert.equal(await r.text(), "data");
  assert.deepEqual(seen,[base+path,target]);
  assert.equal(r.headers.get("Set-Cookie"),null);
  assert.equal(r.headers.get("Content-Length"),"4");
  assert.equal(r.headers.get("Cache-Control"),"public, max-age=86400");
});

test("latest resolves only to GitHub and is cached briefly",async (t)=>{
  const p="/latest/download/wingsh-update.json";
  const link=base+"/download/v1.0.3/wingsh-update.json";
  t.mock.method(globalThis,"fetch",async uri=>uri.href===link ? new Response("{}") : Response.redirect(link));
  const r=await worker.fetch(new Request(url+p));
  assert.equal(await r.text(),"{}");
  assert.equal(r.headers.get("Cache-Control"),"public, max-age=60");
});

test("block unrelated redirects, errors and HTML from cache",async(t)=>{
  for (const bad of [Response.redirect("https://github.com.fake.test/"),new Response(null,{status:503}),new Response("oops",{headers:{"Content-Type":"text/html"}})]) {
    const mock=t.mock.method(globalThis,"fetch",async()=>bad);
    const r=await worker.fetch(new Request(url+path));
    assert.equal(r.status,502);
    assert.equal(r.headers.get("Cache-Control"),"no-store");
    assert.equal(mock.mock.callCount(),1);
    mock.mock.restore();
  }
});
