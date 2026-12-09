package main

import (
	"bytes"
	"fmt"
	"html/template"
	"math"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The panel page follows use-it-or-lose-it (uioli) closely: the same tokens,
// components, theme sync and key-loading shell. It is self-contained (no
// outside requests) and shown inside the management panel's iframe.
//
// Two documents share the head and the script:
//   - the shell, served at the /devices resource without authentication. It
//     carries no data, only the key form and the script.
//   - the page, returned by GET /v0/management/device-invites/page with the
//     management key. The script fetches it and swaps in its #app.

const pageCSS = `
:root{
  color-scheme:light dark;
  --bg:#faf9f5;--bg-2:#f0eee8;
  --ink:#2d2a26;--muted:#6d6760;
  --glass:rgb(255 255 255 / .58);--glass-strong:rgb(255 255 255 / .85);
  --line:rgb(45 42 38 / .11);--shadow:rgb(45 42 38 / .13);
  --lavender:#c9b8ff;--mint:#a6ead0;--peach:#ffcfae;--pink:#ffb6ca;--sky:#b7dcff;--butter:#fff0a6;
  --liquid-ok:#7fd9b5;--liquid-warm:#ffc46b;--liquid-hot:#ff8fab;
  --btn-ink:#2d2a26;--focus:#2d2a26;
  --blob-opacity:.34;
  --tint-bad:color-mix(in srgb,var(--pink) 34%,var(--glass));--tint-bad-line:color-mix(in srgb,var(--pink) 70%,transparent);
  --tint-warn:color-mix(in srgb,var(--butter) 50%,var(--glass));--tint-warn-line:color-mix(in srgb,#e0b400 45%,transparent);
  --tint-info:color-mix(in srgb,var(--lavender) 30%,var(--glass));--tint-info-line:color-mix(in srgb,var(--lavender) 75%,transparent);
  --icon-bad:#c0365e;--icon-warn:#9a7400;--icon-info:#6a52c8;
}
/*DARK*/
*{box-sizing:border-box}
html{scroll-padding-top:96px;scrollbar-color:var(--lavender) transparent;background:var(--bg-2)}
body{margin:0;min-height:100dvh;color:var(--ink);background:linear-gradient(160deg,var(--bg),var(--bg-2));
  font:15px/1.5 ui-rounded,"SF Pro Rounded","Nunito","Segoe UI Variable Text","Segoe UI",system-ui,sans-serif}
:focus-visible{outline:3px solid var(--focus);outline-offset:3px;border-radius:12px}
::selection{background:color-mix(in srgb,var(--lavender) 55%,transparent);color:var(--ink)}
.sr-only{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%);white-space:nowrap}

/* ---- floating bubbles ---- */
.blobs{position:fixed;inset:0;z-index:-1;overflow:clip;pointer-events:none}
.blobs i{position:absolute;border-radius:50%;filter:blur(36px);opacity:var(--blob-opacity)}
.blobs i:nth-child(1){width:340px;height:340px;background:var(--lavender);top:-80px;left:-60px;--dx:60px;--dy:40px;--t:26s}
.blobs i:nth-child(2){width:260px;height:260px;background:var(--mint);top:30%;right:-70px;--dx:-50px;--dy:70px;--t:31s}
.blobs i:nth-child(3){width:220px;height:220px;background:var(--peach);bottom:-60px;left:18%;--dx:70px;--dy:-50px;--t:23s}
.blobs i:nth-child(4){width:180px;height:180px;background:var(--pink);top:12%;left:46%;--dx:-40px;--dy:60px;--t:35s}
.blobs i:nth-child(5){width:140px;height:140px;background:var(--sky);bottom:14%;right:22%;--dx:40px;--dy:-40px;--t:28s}
@media (prefers-reduced-motion:no-preference){
  .blobs i{animation:drift var(--t) ease-in-out infinite alternate}
}
@keyframes drift{to{translate:var(--dx) var(--dy);scale:1.12}}

/* ---- sticky glass header ---- */
main{max-width:1080px;margin:0 auto;padding:0 16px 40px}
.bar{position:sticky;top:0;z-index:5;container-type:scroll-state;container-name:bar;padding-top:12px;margin:0 -4px}
.bar-inner{display:flex;flex-wrap:wrap;gap:12px;align-items:center;justify-content:space-between;
  padding:12px 14px 12px 16px;border-radius:28px;background:var(--glass);border:1px solid var(--line);
  -webkit-backdrop-filter:blur(18px) saturate(1.4);backdrop-filter:blur(18px) saturate(1.4);
  transition:box-shadow .3s,background-color .3s}
@container bar scroll-state(stuck:top){
  .bar-inner{background:var(--glass-strong);box-shadow:0 12px 32px -12px var(--shadow)}
}
.brand{display:flex;align-items:center;gap:12px;min-width:0}
.logo{flex:none;width:40px;height:40px;border-radius:50%;
  background:conic-gradient(from 200deg,var(--lavender),var(--pink),var(--peach),var(--mint),var(--sky),var(--lavender));
  box-shadow:inset 0 -6px 12px rgb(0 0 0 / .08),0 6px 16px -6px var(--shadow)}
h1{font-size:20px;line-height:1.2;margin:0;letter-spacing:-.015em}
.sub{color:var(--muted);font-size:13px}
.actions{display:flex;gap:8px;align-items:center;flex-wrap:wrap}
.btn{--spring:linear(0,.016 .5%,.06 1%,.226 2%,1.116 5.4%,1.375 6.6%,1.527 7.7%,1.565 8.2%,1.585 8.8%,1.581 9.3%,1.559 9.8%,1.458 10.9%,.937 14.3%,.784 15.5%,.693 16.6%,.67 17.1%,.657 17.7%,.671 18.7%,.729 19.8%,1.042 23.3%,1.13 24.5%,1.182 25.6%,1.201 26.7%,1.192 27.7%,1.156 28.8%,.977 32.2%,.925 33.4%,.894 34.5%,.882 35.6%,.887 36.6%,.907 37.7%,1.045 42.4%,1.069 44.5%,1.059 46.3%,.979 50.9%,.96 53.4%,.966 55.3%,1.013 59.9%,1.024 62.3%,.986 71.2%,1.008 79.9%,.995 88.9%,1);
  appearance:none;border:0;cursor:pointer;font:inherit;font-weight:700;font-size:14px;text-decoration:none;
  display:inline-flex;align-items:center;gap:8px;min-height:40px;padding:8px 16px;border-radius:999px;color:var(--btn-ink);
  background:linear-gradient(135deg,var(--lavender),var(--pink));box-shadow:inset 0 2px 0 rgb(255 255 255 / .45),0 8px 18px -8px var(--shadow);
  transition:scale .3s ease-out;transition-timing-function:var(--spring)}
.btn.ghost{background:var(--glass-strong);color:var(--ink);box-shadow:inset 0 0 0 1px var(--line)}
.btn.small{font-size:13px;min-height:34px;padding:6px 12px}
.btn.danger{background:var(--glass-strong);color:var(--icon-bad);box-shadow:inset 0 0 0 1px color-mix(in srgb,var(--pink) 70%,transparent);font-size:13px;min-height:34px;padding:6px 12px}
.btn:disabled{opacity:.5;cursor:not-allowed}
@media (prefers-reduced-motion:no-preference){
  .btn:not(:disabled):hover{scale:1.06}
  .btn:not(:disabled):active{scale:.96}
  .btn{transition-duration:.8s}
}
.btn .dot{width:10px;height:10px;border-radius:50%;background:currentColor;opacity:.7}
html[data-busy] .btn.refresh .dot{animation:pulse 1s ease-in-out infinite alternate}
@keyframes pulse{to{scale:1.6;opacity:.25}}
.linkish{appearance:none;border:0;padding:0;background:none;color:inherit;font:inherit;font-weight:600;text-decoration:underline;text-underline-offset:2px;cursor:pointer}

/* ---- notices ---- */
.notice{margin:14px 0 0;padding:10px 14px;border-radius:18px;background:var(--glass);border:1px solid var(--line)}
.notice[hidden]{display:none}
.notice.bad{background:var(--tint-bad);border-color:var(--tint-bad-line)}
.notice.unused{background:var(--tint-warn);border-color:var(--tint-warn-line)}
.notice.info{background:var(--tint-info);border-color:var(--tint-info-line)}
.notice a{color:inherit;font-weight:600;text-underline-offset:2px}
.keyform{display:flex;flex-wrap:wrap;align-items:center;gap:10px}
.keyform input{flex:1 1 220px;min-width:0;padding:8px 12px;border-radius:12px;border:1px solid var(--line);background:var(--glass-strong);color:var(--ink);font:inherit}

/* ---- hero ---- */
.hero{display:grid;grid-template-columns:auto 1fr auto;gap:20px;align-items:center;margin:18px 0;padding:20px;border-radius:32px;
  background:var(--glass);border:1px solid var(--line);box-shadow:0 18px 40px -24px var(--shadow)}
.stack{display:flex;flex-direction:column;align-items:center;gap:2px;min-width:56px}
.big{font-size:32px;font-weight:800;letter-spacing:-.02em;line-height:1;font-variant-numeric:tabular-nums}
.counts{font-weight:700}
.chips{display:flex;flex-wrap:wrap;gap:6px;margin-top:10px}
.chip{font-size:12.5px;font-weight:600;padding:3px 10px;border-radius:999px;background:var(--glass-strong);border:1px solid var(--line);overflow-wrap:anywhere}
.chip .dot{display:inline-block;width:8px;height:8px;border-radius:50%;background:var(--mint);margin-right:6px;vertical-align:1px}
.chip .dot.off{background:var(--butter);box-shadow:inset 0 0 0 1px var(--tint-warn-line)}
.hero-wrap{container-type:inline-size}
@container (width < 460px){.hero{grid-template-columns:1fr;justify-items:center;text-align:center}.chips{justify-content:center}}

/* ---- table as bubble rows ---- */
.table-wrap{container-type:inline-size;container-name:tbl;border-radius:28px}
table{width:100%;border-collapse:separate;border-spacing:0 10px}
thead th{font-size:11.5px;font-weight:800;letter-spacing:.06em;text-transform:uppercase;color:var(--muted);text-align:left;padding:6px 14px 0}
tbody th,tbody td{background:var(--glass);padding:14px;text-align:left;vertical-align:middle;
  border-block:1px solid var(--line);-webkit-backdrop-filter:blur(10px);backdrop-filter:blur(10px)}
tbody th{border-inline-start:1px solid var(--line);border-radius:24px 0 0 24px;font-weight:600}
tbody td:last-child{border-inline-end:1px solid var(--line);border-radius:0 24px 24px 0;text-align:right}
tbody tr.revoked th,tbody tr.revoked td{opacity:.55}
tbody tr.revoked td.act{opacity:1}
.name{display:block;overflow-wrap:anywhere}
.meta{display:block;color:var(--muted);font-size:12.5px;font-weight:400}
.num{font-variant-numeric:tabular-nums;font-weight:700}
.meter{display:block;width:90px;height:8px;border-radius:99px;background:var(--glass-strong);box-shadow:inset 0 0 0 1px var(--line);overflow:hidden;margin-top:4px}
.meter i{display:block;height:100%;border-radius:99px;background:var(--lavender)}
.row-actions{display:inline-flex;flex-wrap:wrap;justify-content:flex-end;gap:8px}
tbody td.empty-row{text-align:center;color:var(--muted);border-inline-start:1px solid var(--line);border-radius:24px}

.pill{display:inline-block;font-size:12.5px;font-weight:700;padding:3px 10px;border-radius:999px;white-space:nowrap}
.pill.ok{background:var(--mint);color:#1f3b30}
.pill.warn{background:var(--butter);color:#4a3d00}
.pill.bad{background:var(--pink);color:#4a1424}
.pill.next{background:var(--lavender);color:#2d2a26}
.pill.idle{background:var(--glass-strong);color:var(--ink);box-shadow:inset 0 0 0 1px var(--line)}

/* first paint only: rows pop in with a spring */
@media (prefers-reduced-motion:no-preference){
  html:not([data-live]) tbody tr{animation:pop .7s backwards;animation-delay:calc(var(--i) * 70ms);
    animation-timing-function:linear(0,.25 7%,.78 17%,1.06 27%,1.1 33%,1.03 45%,.99 60%,1)}
}
@keyframes pop{from{opacity:0;translate:0 14px;scale:.97}}

/* medium: still a table, just tighter */
@container tbl (600px <= width < 760px){
  table{border-spacing:0 8px}
  thead th{font-size:10.5px;padding:4px 8px 0;white-space:nowrap}
  tbody th,tbody td{padding:10px 8px}
  tbody th{padding-inline-start:12px;border-radius:20px 0 0 20px}
  tbody td:last-child{padding-inline-end:12px;border-radius:0 20px 20px 0}
  .meta{font-size:11.5px}
  .meter{width:64px;height:6px}
  .pill{font-size:11.5px;padding:2px 8px}
}

/* narrow: each device becomes a card: name and status, then the figures, then the actions */
@container tbl (width < 600px){
  table,thead,tbody,tr,th,td{display:block}
  thead{display:none}
  table{border-spacing:0}
  tbody tr{display:flex;flex-wrap:wrap;align-items:center;padding:12px 16px 14px;margin-block-end:10px;
    border-radius:22px;background:var(--glass);border:1px solid var(--line);overflow:clip}
  tbody tr::before{content:"";order:1;flex-basis:100%}
  tbody th,tbody td{background:transparent;border:0;border-radius:0;-webkit-backdrop-filter:none;backdrop-filter:none;padding:0}
  tbody td:last-child{border:0;border-radius:0}
  tbody th{flex:1 1 0;min-width:0}
  tbody td{order:2;flex:1 1 50%;min-width:0;align-self:stretch;display:flex;flex-direction:column;align-items:flex-start;gap:2px;margin-top:10px;padding:10px 10px 0 0;border-top:1px solid var(--line);text-align:left}
  tbody td::before{content:attr(data-label);font-size:10.5px;font-weight:800;letter-spacing:.05em;text-transform:uppercase;color:var(--muted)}
  tbody td.st{order:0;flex:none;margin:0 0 0 10px;padding:0;border:0}
  tbody td.act{order:3;flex:1 1 100%;flex-direction:row;justify-content:flex-end;padding:0;border:0}
  tbody td.st::before,tbody td.act::before{content:none}
  tbody td.act:empty{display:none}
  tbody td.empty-row{order:0;flex-basis:100%;margin:0;padding:0;border:0;align-items:center}
  tbody td.empty-row::before{content:none}
  .meter{width:100%;max-width:110px;height:7px}
}

/* ---- tabs ---- */
.tabs{display:flex;gap:2px;width:max-content;max-width:100%;margin:18px 0 4px;padding:3px;overflow-x:auto;scrollbar-width:none;
  border:1px solid var(--line);border-radius:999px;background:var(--glass)}
.tabs button{flex:none;padding:7px 14px;border:0;border-radius:999px;background:none;color:var(--muted);font:inherit;font-size:14px;font-weight:700;cursor:pointer}
.tabs button:hover{color:var(--ink)}
.tabs button[aria-selected="true"]{background:var(--lavender);color:#2b2540}
.tabs button:focus-visible{outline-offset:-3px;border-radius:999px}
.view[hidden]{display:none}

/* ---- cards and the invite form ---- */
.card{margin:18px 0;padding:18px 20px;border-radius:28px;background:var(--glass);border:1px solid var(--line);box-shadow:0 18px 40px -24px var(--shadow)}
.card h2{font-size:17px;line-height:1.3;margin:0 0 4px;letter-spacing:-.01em;overflow-wrap:anywhere}
.note{font-size:13.5px;color:var(--muted);margin:8px 0 0}
.note a{color:inherit;font-weight:600;text-underline-offset:2px}
.form-row{display:flex;flex-wrap:wrap;gap:12px;align-items:flex-end;margin-top:14px}
.field{display:flex;flex-direction:column;gap:4px;flex:1 1 200px;min-width:0}
.field.cmd-field{flex:0 1 150px}
.field label{font-size:11.5px;font-weight:800;letter-spacing:.06em;text-transform:uppercase;color:var(--muted)}
.input{min-height:40px;padding:8px 12px;border-radius:12px;border:1px solid var(--line);background:var(--glass-strong);color:var(--ink);font:inherit;font-size:14px}
.input:read-only{background:transparent;color:var(--muted)}
.linkbox{margin-top:14px;padding:12px 14px;border-radius:18px;background:color-mix(in srgb,var(--mint) 30%,var(--glass));border:1px solid color-mix(in srgb,var(--mint) 70%,transparent)}
.linkhead{display:flex;flex-wrap:wrap;justify-content:space-between;align-items:center;gap:6px 10px;margin-bottom:6px}
.linkhead b{overflow-wrap:anywhere}
.linkbtns{display:flex;flex-wrap:wrap;gap:8px;margin-top:10px}
.mono{font-family:ui-monospace,"Cascadia Mono",SFMono-Regular,Consolas,monospace;font-size:12.5px;overflow-wrap:anywhere;word-break:break-all}
.addr{margin:8px 0 0;padding:10px 14px;border-radius:14px;background:var(--glass-strong);box-shadow:inset 0 0 0 1px var(--line);font-size:13.5px}
.pending{display:flex;flex-wrap:wrap;justify-content:space-between;align-items:center;gap:6px 10px;padding:8px 10px 8px 16px;border-radius:999px;
  background:var(--glass-strong);border:1px solid var(--line);font-size:13.5px;margin-top:8px;min-height:46px}
.pending>span:first-child{min-width:0;overflow-wrap:anywhere}
.pending-end{display:flex;align-items:center;gap:8px;margin-inline-start:auto}
.pending .chip{font-size:11.5px;padding:1px 8px}
@media (max-width:560px){.pending{border-radius:20px}}

/* ---- about ---- */
.about-view section{margin-top:18px}
.about-view h2{margin:0 6px 10px;font-size:20px;line-height:1.3;letter-spacing:-.01em}
.topics{display:grid;gap:8px}
.topic{border-radius:20px;background:var(--glass);border:1px solid var(--line)}
.topic summary{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:12px 16px;list-style:none;font-weight:700;cursor:pointer;border-radius:20px}
.topic summary::-webkit-details-marker{display:none}
.topic .chev{flex:none;width:18px;height:18px;color:var(--muted)}
.topic[open] .chev{rotate:90deg}
.topic p{margin:0;padding:0 16px 14px;max-width:70ch;color:var(--muted);font-size:14px}
.about-settings{padding:16px 18px;border-radius:24px;background:var(--glass);border:1px solid var(--line)}
.about-view .about-settings h2{margin:0 0 4px}
.about-settings>.meta{margin-top:8px;font-size:13px}
.about-settings a{color:inherit;font-weight:600;text-underline-offset:2px}
.about-settings code{font-size:12px;overflow-wrap:anywhere}
.legend{display:grid;gap:8px;margin:12px 0 0;padding:0}
.legend div{display:flex;align-items:center;gap:12px;min-width:0}
.legend dt{flex:none}
.legend dd{margin:0;min-width:0;overflow-wrap:anywhere;font-weight:600}
.rank{display:grid;place-items:center;width:30px;height:30px;border-radius:50%;font-weight:800;font-size:13px;
  background:var(--lavender);color:#2b2540;box-shadow:inset 0 2px 0 rgb(255 255 255 / .5)}
@media (prefers-reduced-motion:no-preference){
  .chev{transition:rotate .2s ease-out}
  .tabs button{transition:background-color .2s,color .2s}
}
`

// darkTokens match the panel's dark theme; they also apply when the OS is dark
// and no panel theme is set.
const darkTokens = `
    --bg:#1d1b18;--bg-2:#151412;
    --ink:#f6f4f1;--muted:#c9c3bb;
    --glass:rgb(42 39 35 / .66);--glass-strong:rgb(46 42 38 / .9);
    --line:rgb(246 244 241 / .1);--shadow:rgb(0 0 0 / .42);
    --lavender:#a898e0;--mint:#6fc7a4;--peach:#e3a27f;--pink:#e08ea4;--sky:#86afd8;--butter:#d6c46a;
    --liquid-ok:#6fcfa8;--liquid-warm:#eeb257;--liquid-hot:#ee839d;
    --btn-ink:#151412;--focus:#f6f4f1;
    --blob-opacity:.14;
    --tint-bad:color-mix(in srgb,var(--pink) 13%,var(--glass-strong));--tint-bad-line:color-mix(in srgb,var(--pink) 45%,transparent);
    --tint-warn:color-mix(in srgb,var(--butter) 11%,var(--glass-strong));--tint-warn-line:color-mix(in srgb,var(--butter) 40%,transparent);
    --tint-info:color-mix(in srgb,var(--lavender) 13%,var(--glass-strong));--tint-info-line:color-mix(in srgb,var(--lavender) 45%,transparent);
    --icon-bad:var(--pink);--icon-warn:var(--butter);--icon-info:var(--lavender);
`

// whiteTokens match the panel's "white" theme: pure white surfaces, same pastel accents.
const whiteTokens = `
    --bg:#ffffff;--bg-2:#f6f6f6;
    --glass:rgb(255 255 255 / .7);--glass-strong:rgb(255 255 255 / .9);
    --line:rgb(0 0 0 / .1);--shadow:rgb(0 0 0 / .1);
    --blob-opacity:.24;--surface:#ffffff;
`

// pageStyles wires the dark palette to both the OS setting and data-theme,
// which themeJS copies from the management panel's own theme switcher.
var pageStyles = strings.Replace(pageCSS, "/*DARK*/",
	"@media (prefers-color-scheme:dark){:root:not([data-theme]){"+darkTokens+"}}\n"+
		":root[data-theme=\"dark\"]{color-scheme:dark;"+darkTokens+"}\n"+
		":root[data-theme=\"light\"]{color-scheme:light}\n"+
		":root[data-theme=\"white\"]{color-scheme:light;"+whiteTokens+"}\n", 1)

// themeJS runs in <head> before first paint. Inside the panel's iframe it
// follows the panel's <html data-theme> ("dark", "white", or absent for light)
// and later switches; opened on its own it leaves the OS setting in charge.
const themeJS = `
(()=>{const root=document.documentElement;let p;
try{if(window.parent!==window)p=window.parent.document.documentElement;}catch{}
if(!p)return;
const sync=()=>{const t=p.getAttribute('data-theme');root.dataset.theme=t==='dark'||t==='white'?t:'light';};
sync();new MutationObserver(sync).observe(p,{attributes:true,attributeFilter:['data-theme']});})();
`

// pageJS loads the page with the management key (as uioli does), runs the
// tabs and countdowns, and sends the owner's actions to the POST routes. It
// writes data into the page only through textContent and attributes.
const pageJS = `
(()=>{
const root=document.documentElement;
const BASE='/v0/management/` + pluginName + `/';
const DATA='/v0/management/` + pluginName + `/page';
const SESSION_KEY='devinv-key';
// The stored panel value whose key was refused, so a stale key is not retried: the proxy bans
// the address from the whole management API after a few refused keys.
const PANEL_BAD='devinv-panel-key-refused';
// A header value must be printable ASCII, or fetch throws before sending anything.
const sendable=k=>/^[ -~]+$/.test(k);
function managementKey(){
  try{const k=sessionStorage.getItem(SESSION_KEY);if(k&&sendable(k))return {key:k};}catch{}
  // A key the panel remembers is kept in localStorage under a fixed XOR (the panel notes it
  // is not a security boundary). Read it so the page works without asking.
  try{const raw=localStorage.getItem('cli-proxy-auth');
    if(raw&&raw.startsWith('enc::v2::')&&localStorage.getItem(PANEL_BAD)!==raw){
      const salt=new TextEncoder().encode('cli-proxy-api-webui::secure-storage|'+location.host);
      const bin=atob(raw.slice(9));const out=new Uint8Array(bin.length);
      for(let i=0;i<bin.length;i++)out[i]=bin.charCodeAt(i)^salt[i%salt.length];
      const st=JSON.parse(new TextDecoder().decode(out));const k=st&&st.state&&st.state.managementKey;
      if(k&&sendable(String(k)))return {key:String(k),panel:raw};}}catch{}
  return null;}
let asking=false;
// showShell puts the empty shell back with msg, and the key form if form is set.
function showShell(msg,form){
  if(asking)return;asking=true;
  const app=document.createElement('main');app.id='app';
  app.append(document.getElementById('shell-tpl').content.cloneNode(true));
  document.getElementById('app').replaceWith(app);
  applyTab(currentTab(),false);
  app.querySelector('#shell-status').textContent=msg;
  if(form){app.querySelector('#keyform').hidden=false;app.querySelector('#key').focus();}}
const askKey=msg=>showShell(msg,true);
const NEED_KEY='Enter the management key to see your devices.';
// refused handles the answers that mean the key or the address was refused.
async function refused(r,cred){
  if(r.status===401){
    try{if(cred.panel)localStorage.setItem(PANEL_BAD,cred.panel);else sessionStorage.removeItem(SESSION_KEY);}catch{}
    askKey('That management key was not accepted.');return true;}
  if(r.status===403){
    // Not a wrong key: the proxy refuses this address (remote management off, or banned
    // after too many refused keys). Asking for another key would not help.
    let why='';try{why=(await r.json()).error||'';}catch{}
    showShell('The proxy refused access'+(why?': '+why:'.'),false);return true;}
  return false;}
function say(id,msg){const el=document.getElementById(id);if(!el)return;el.textContent=msg||'';el.hidden=!msg;}

// ---- state kept across reloads of the page data ----
let reinv=null; // {id,name,command}: the Invite form is re-inviting this device
let ready=null; // {link,id,expiresAt,name,reinvite}: the link just made, shown only here

async function pull(){
  if(asking)return;
  const cred=managementKey();
  if(!cred){askKey(NEED_KEY);return;}
  root.dataset.busy='';
  try{
    const r=await fetch(DATA,{cache:'no-store',headers:{Authorization:'Bearer '+cred.key}});
    if(await refused(r,cred))return;
    if(!r.ok)throw new Error('HTTP '+r.status);
    const doc=new DOMParser().parseFromString(await r.text(),'text/html');
    const next=doc.getElementById('app');
    if(next){
      const focusId=document.activeElement&&document.activeElement.id;
      const n=document.getElementById('invite-name'),c=document.getElementById('invite-command');
      const typed=n&&c&&!reinv?{name:n.value,command:c.value}:null;
      document.getElementById('app').replaceWith(next);
      if(typed){const n2=document.getElementById('invite-name'),c2=document.getElementById('invite-command');
        if(n2)n2.value=typed.name;if(c2)c2.value=typed.command;}
      afterSwap();
      if(focusId){const el=document.getElementById(focusId);if(el)el.focus();}}
  }catch(e){
    const st=document.getElementById('shell-status');
    if(st)st.textContent='Could not load: '+e.message;else say('devices-msg','Could not update: '+e.message);}
  finally{delete root.dataset.busy;root.dataset.live='';tick();}
}
// post sends an action and returns the answer, or null after showing why it failed in msgId.
async function post(path,body,msgId){
  say(msgId,'');
  const cred=managementKey();
  if(!cred){askKey(NEED_KEY);return null;}
  let r;
  try{r=await fetch(BASE+path,{method:'POST',cache:'no-store',
    headers:{Authorization:'Bearer '+cred.key,'Content-Type':'application/json'},body:JSON.stringify(body)});}
  catch(e){say(msgId,"Couldn't reach the proxy. Check the connection and try again.");return null;}
  if(await refused(r,cred))return null;
  let data=null;try{data=await r.json();}catch{}
  if(!r.ok){say(msgId,(data&&data.error)||('The proxy answered with an error (HTTP '+r.status+').'));return null;}
  return data||{};}

// ---- times ----
function ago(ms){const m=Math.floor(Math.max(0,ms)/6e4),h=Math.floor(m/60),d=Math.floor(h/24);
  if(m<1)return 'Just now';if(m<60)return m+' min ago';if(h<24)return h+(h===1?' hour ago':' hours ago');
  if(d<2)return 'Yesterday';return d+' days ago';}
function left(ms){if(ms<6e4)return Math.ceil(ms/1e3)+' s left';return Math.ceil(ms/6e4)+' min left';}
function clock(ms){const s=Math.ceil(ms/1e3),m=Math.floor(s/60),r=s%60;return 'Expires in '+m+':'+String(r).padStart(2,'0');}
function tick(){const now=Date.now();
  document.querySelectorAll('time[data-ago]').forEach(t=>{const v=Date.parse(t.dateTime);
    if(!isNaN(v)){const s=ago(now-v);t.textContent=t.dataset.ago==='lower'?s.toLowerCase():s;}});
  document.querySelectorAll('[data-expires]').forEach(p=>{const ms=Date.parse(p.dataset.expires)-now;
    if(isNaN(ms))return;
    if(ms>0){p.textContent='clock' in p.dataset?clock(ms):left(ms);return;}
    p.textContent='Expired';p.className='pill idle';delete p.dataset.expires;
    const row=p.closest('.pending,.linkbox');
    if(row)row.querySelectorAll('[data-cancel],#copy-link').forEach(b=>b.remove());});}

// ---- tabs (the viewer's tab comes from the address or the last visit) ----
const TABS=['devices','invite','tunnel','about'],TAB='devinv-tab';
function currentTab(){const h=location.hash.slice(1);if(TABS.includes(h))return h;
  let v=null;try{v=localStorage.getItem(TAB);}catch{}return TABS.includes(v)?v:'devices';}
function applyTab(name,focus){
  const bar=document.querySelector('#app .tabs');
  if(!bar){document.querySelectorAll('[data-view]').forEach(v=>v.hidden=true);delete root.dataset.tab;return;}
  if(!TABS.includes(name))name='devices';
  bar.querySelectorAll('[role="tab"]').forEach(t=>{const on=t.dataset.tab===name;
    t.setAttribute('aria-selected',on);t.tabIndex=on?0:-1;if(on&&focus)t.focus();});
  document.querySelectorAll('[data-view]').forEach(v=>v.hidden=v.dataset.view!==name);
  root.dataset.tab=name;}
function pickTab(name,focus){try{localStorage.setItem(TAB,name);}catch{}
  history.replaceState(null,'',name==='devices'?location.pathname+location.search:'#'+name);applyTab(name,focus);}
window.addEventListener('hashchange',()=>applyTab(currentTab(),false));
document.addEventListener('keydown',e=>{const t=e.target.closest('[role="tab"][data-tab]');if(!t)return;
  const i=TABS.indexOf(t.dataset.tab);let j;
  if(e.key==='ArrowRight')j=(i+1)%TABS.length;else if(e.key==='ArrowLeft')j=(i+TABS.length-1)%TABS.length;
  else if(e.key==='Home')j=0;else if(e.key==='End')j=TABS.length-1;else return;
  e.preventDefault();pickTab(TABS[j],true);});

// ---- invite form: a new device, or a re-invite of an existing one ----
function applyReinvite(){
  const n=document.getElementById('invite-name'),c=document.getElementById('invite-command'),d=document.getElementById('invite-device');
  const note=document.getElementById('reinvite-note'),title=document.getElementById('invite-title');
  if(!n||!c||!d||!note||!title)return;
  if(reinv){n.value=reinv.name;c.value=reinv.command;d.value=reinv.id;n.readOnly=c.readOnly=true;note.hidden=false;
    title.textContent='Re-invite '+reinv.name;
    document.getElementById('reinvite-text').textContent='This makes a new setup link for '+reinv.name+'. Its old key stops working once the new link is used. Its name and usage history stay.';}
  else{if(n.readOnly){n.value='';c.value='bolt';}n.readOnly=c.readOnly=false;d.value='';note.hidden=true;title.textContent='Invite a device';}}
function renderReady(){
  const box=document.getElementById('ready');if(!box)return;box.replaceChildren();if(!ready)return;
  const el=(tag,cls,text)=>{const e=document.createElement(tag);if(cls)e.className=cls;if(text!=null)e.textContent=text;return e;};
  const card=el('div','linkbox');card.setAttribute('role','region');card.setAttribute('aria-label','Link ready');
  const head=el('div','linkhead');const pill=el('span','pill warn','');pill.dataset.expires=ready.expiresAt;pill.dataset.clock='';
  head.append(el('b',null,'Link ready for '+ready.name),pill);
  const link=el('div','mono',ready.link);link.id='ready-link';
  const note=el('p','note','This link is shown only once. Copy it now and open it on the device you want to add.'+
    (ready.reinvite?' The old key on '+ready.name+' stops working once this link is used.':''));
  const btns=el('div','linkbtns');
  const copy=el('button','btn small','Copy link');copy.type='button';copy.id='copy-link';
  const cancel=el('button','btn ghost small','Cancel invite');cancel.type='button';cancel.dataset.cancel=ready.id;
  const done=el('button','btn ghost small','Done');done.type='button';done.id='ready-done';
  btns.append(copy,cancel,done);card.append(head,link,note,btns);box.append(card);tick();}
async function copyLink(btn){const el=document.getElementById('ready-link');if(!el)return;
  const done=()=>{btn.textContent='Copied';setTimeout(()=>{btn.textContent='Copy link';},1500);};
  const pick=()=>{const r=document.createRange();r.selectNodeContents(el);const s=getSelection();s.removeAllRanges();s.addRange(r);btn.textContent='Press Ctrl+C';};
  try{await navigator.clipboard.writeText(el.textContent);done();}catch{pick();}}
function afterSwap(){applyTab(currentTab(),false);applyReinvite();renderReady();tick();}

document.addEventListener('click',async e=>{
  const t=e.target.closest('[role="tab"][data-tab]');if(t){pickTab(t.dataset.tab,false);return;}
  const g=e.target.closest('[data-goto]');
  if(g){reinv=null;applyReinvite();pickTab(g.dataset.goto,false);const n=document.getElementById('invite-name');if(n)n.focus();return;}
  if(e.target.closest('#refresh')){pull();return;}
  const ri=e.target.closest('[data-reinvite]');
  if(ri){reinv={id:ri.dataset.reinvite,name:ri.dataset.name,command:ri.dataset.command};applyReinvite();say('invite-msg','');
    pickTab('invite',false);const b=document.getElementById('create-link');if(b)b.focus();return;}
  if(e.target.closest('#reinvite-exit')){reinv=null;applyReinvite();const n=document.getElementById('invite-name');if(n)n.focus();return;}
  const rv=e.target.closest('[data-revoke]');
  if(rv){
    if(!confirm('Revoke '+rv.dataset.name+'? Its key stops working right away. To use it again, invite it as a new device.'))return;
    rv.disabled=true;
    if(await post('devices/revoke',{id:rv.dataset.revoke},'devices-msg'))pull();else rv.disabled=false;return;}
  const dl=e.target.closest('[data-delete]');
  if(dl){
    if(!confirm('Delete "'+dl.dataset.name+'"? Its usage history is removed too. This can\'t be undone.'))return;
    dl.disabled=true;
    if(await post('devices/delete',{id:dl.dataset.delete},'devices-msg'))pull();else dl.disabled=false;return;}
  const da=e.target.closest('[data-delete-revoked]');
  if(da){
    if(!confirm('Delete '+da.dataset.count+' revoked devices? Their usage history is removed too. This can\'t be undone.'))return;
    da.disabled=true;
    if(await post('devices/delete-revoked',{},'devices-msg'))pull();else da.disabled=false;return;}
  const cn=e.target.closest('[data-cancel]');
  if(cn){cn.disabled=true;const id=cn.dataset.cancel;
    if(await post('invites/cancel',{id},'invite-msg')){if(ready&&ready.id===id)ready=null;renderReady();pull();}else cn.disabled=false;return;}
  const cp=e.target.closest('#copy-link');if(cp){copyLink(cp);return;}
  if(e.target.closest('#ready-done')){ready=null;renderReady();pull();return;}
  // Inside the panel, open its page by route so it works wherever the panel is served from.
  const p=e.target.closest('a[data-panel]');
  if(p&&e.button===0&&!e.ctrlKey&&!e.metaKey&&!e.shiftKey){try{if(window.parent!==window){window.parent.location.hash=p.dataset.panel;e.preventDefault();}}catch{}}
});
document.addEventListener('submit',async e=>{
  if(e.target.id==='keyform'){e.preventDefault();
    const v=e.target.querySelector('#key').value.trim();if(!v)return;
    if(!sendable(v)){document.getElementById('shell-status').textContent='A management key uses only letters, digits and symbols.';return;}
    try{sessionStorage.setItem(SESSION_KEY,v);}catch{}
    asking=false;pull();return;}
  if(e.target.id!=='invite-form')return;
  e.preventDefault();
  const btn=document.getElementById('create-link');if(!btn||btn.disabled)return;
  const n=document.getElementById('invite-name'),c=document.getElementById('invite-command');
  const body=reinv?{deviceId:reinv.id}:{name:n.value.trim(),command:c.value.trim()||'bolt'};
  btn.disabled=true;
  const data=await post('invites',body,'invite-msg');
  btn.disabled=false;
  if(!data)return;
  ready={link:String(data.link||''),id:String(data.id||''),expiresAt:String(data.expiresAt||''),
    name:reinv?reinv.name:body.name,reinvite:!!reinv};
  reinv=null;n.readOnly=false;n.value='';c.value='bolt';applyReinvite();renderReady();
  const cp=document.getElementById('copy-link');if(cp)cp.focus();
  // The link stays on screen across this reload; only the pending list changes under it.
  pull();
});
setInterval(tick,1e3);
if(document.querySelector('#app #keyform'))pull();else{afterSwap();root.dataset.live='';}
})();
`

// chevronIcon marks a disclosure; CSS turns it when the disclosure opens.
const chevronIcon = `<svg class="chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m9 6 6 6-6 6"/></svg>`

// shellApp is #app in the shell: the header and the key form, no data.
const shellApp = `<header class="bar"><div class="bar-inner"><div class="brand"><span class="logo" aria-hidden="true"></span><div><h1>` + pluginTitle + `</h1><div class="sub" id="shell-status">Loading…</div></div></div></div></header>` +
	`<form id="keyform" class="notice keyform" hidden><label for="key">Management key</label><input id="key" type="password" autocomplete="current-password" required><button class="btn" type="submit">Show devices</button></form>`

// pageStart writes the head and everything before #app's content.
func pageStart(b *bytes.Buffer) {
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8">`)
	b.WriteString(`<meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark"><meta name="referrer" content="no-referrer">`)
	b.WriteString(`<title>` + pluginTitle + `</title><script>` + themeJS + `</script><style>` + pageStyles + `</style></head><body>`)
	b.WriteString(`<div class="blobs" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i></div>`)
	b.WriteString(`<div id="live" class="sr-only" role="status" aria-live="polite"></div>`)
	b.WriteString(`<main id="app">`)
}

// pageEnd closes #app and writes the shell template and the script. Like the
// shell, it must carry no data: it is served without authentication.
func pageEnd(b *bytes.Buffer) {
	b.WriteString(`</main>`)
	b.WriteString(`<template id="shell-tpl">` + shellApp + `</template>`)
	b.WriteString(`<script>` + pageJS + `</script></body></html>`)
}

// renderShell is the page served at the /devices resource, which is not
// authenticated. Its script loads the real page with the management key.
func renderShell() []byte {
	var b bytes.Buffer
	pageStart(&b)
	b.WriteString(shellApp)
	b.WriteString(`<noscript><p class="notice">This page needs JavaScript.</p></noscript>`)
	pageEnd(&b)
	return b.Bytes()
}

type deviceRow struct {
	I                   int
	ID, Name, Command   string
	Meta                string
	LastISO, LastText   string
	HasWeek             bool
	WeekText, TodayText string
	WeekPct             int
	Status, PillClass   string
	Revoked             bool
}

type inviteRow struct {
	ID, Name, Command       string
	Reinvite                bool
	AtISO, AtText           string // created (pending) or used/expired (recent)
	ExpiresISO, LeftText    string
	Status, PillClass, Verb string
}

type topic struct{ Title, Text string }

type pageData struct {
	PublicURL, PublicHost string
	Count                 int
	CountsLine            string
	RevokedCount          int
	Rows                  []deviceRow
	Pending, Recent       []inviteRow
	Legend                []LegendEntry
	Topics                []topic
	Version, DataFile     string
	Chevron               template.HTML
	NoPublicMsg           string
}

var pageTabs = []struct{ Key, Label string }{
	{"devices", "Devices"}, {"invite", "Invite"}, {"tunnel", "Tunnel"}, {"about", "About"},
}

var aboutTopics = []topic{
	{"What it does", "Each device you invite gets its own key, made when its setup script runs. The device then uses Claude Code through this proxy with that key, and this page adds up each device's tokens so you can see how much it uses."},
	{"Invite links", "A link works once and expires after 30 minutes. Opening it only shows the setup page, so link previews in chat apps don't use it up. The invite is used when the device downloads its setup script. The proxy keeps only a fingerprint (hash) of each link and key, so neither can be read back. That's why a new link is shown just once."},
	{"How revoking works", "Revoke stops a device's key at once: its next request is refused with \"This device's access was revoked\". The files on the device stay but no longer work. To bring it back, invite it again as a new device. Re-invite, on a device that still works, makes a link that gives it a new key. The old key stops working once the new link is used, and the device keeps its name and usage history. A revoked device can be deleted for good with Delete, or all at once with Delete all revoked; its usage history goes too, and its name and command can be used again."},
	{"Privacy", "Devices never see which account served them: the proxy removes the account's organisation ID from their responses, and this page names accounts only by letter (A, B, and so on). Only you see which letter is which account, below. Daily totals are kept for 90 days in devices.json in the plugin's data folder. The status line's figures come from Anthropic's rate-limit headers on requests that pass through the proxy anyway. When the account in use has no figures from the last 10 minutes, the plugin may call Anthropic's usage endpoint with that account's own token, at most once every 5 minutes per account. The plugin makes no other outside calls."},
	{"Status line", "Claude Code on an invited device shows the pool's usage: which account is in use as a letter (for example Account: B), the 5-hour and weekly percentages with reset times, and the pool size (Pool: 3 accounts). No account emails or names reach the device. It needs Node.js 22 or newer on the device. Setup turns it on only when Node is found, and prints a message otherwise; install Node, then make a new invite or use Re-invite for that device (it keeps its name and history) to turn it on. Setup rewrites the device's settings file every time it runs, so hand edits to it are replaced. Devices set up before 0.2.0 need Re-invite to get it. If the proxy can't be reached it shows Proxy: offline, a reading from cache ends in ~, and a revoked device shows Device: access revoked."},
}

func platformName(p string) string {
	switch p {
	case "linux":
		return "Linux"
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	}
	return ""
}

var statusPill = map[string]string{
	"Active": "ok", "Waiting for first use": "next", "Revoked": "idle", "Used": "ok", "Expired": "idle",
}

// compactTokens writes a token count briefly: 999, 1.2k, 12.3k, 840k, 2.1M.
func compactTokens(n int64) string {
	if n < 1000 {
		return strconv.FormatInt(n, 10)
	}
	units := []string{"k", "M", "B", "T"}
	v := float64(n)
	for i, u := range units {
		v /= 1000
		var r float64
		var s string
		if v >= 99.95 {
			r = math.Round(v)
			s = strconv.FormatFloat(r, 'f', 0, 64)
		} else {
			r = math.Round(v*10) / 10
			s = strconv.FormatFloat(r, 'f', -1, 64)
		}
		if r >= 1000 && i < len(units)-1 {
			continue
		}
		return s + u
	}
	return strconv.FormatInt(n, 10)
}

// agoText matches the page script's ago(), for the first paint.
func agoText(d time.Duration) string {
	m := int(math.Max(0, d.Minutes()))
	h, days := m/60, m/60/24
	switch {
	case m < 1:
		return "Just now"
	case m < 60:
		return fmt.Sprintf("%d min ago", m)
	case h == 1:
		return "1 hour ago"
	case h < 24:
		return fmt.Sprintf("%d hours ago", h)
	case days < 2:
		return "Yesterday"
	}
	return fmt.Sprintf("%d days ago", days)
}

// leftText matches the page script's left().
func leftText(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d s left", int(math.Ceil(d.Seconds())))
	}
	return fmt.Sprintf("%d min left", int(math.Ceil(d.Minutes())))
}

func iso(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// renderPage is the panel content (GET page). It asks the host for the
// account legend, so callers must not hold the store lock: pass a copy.
func renderPage(st *State, cfg pluginConfig, now time.Time) []byte {
	d := pageData{
		PublicURL: cfg.publicBase(), Version: pluginVersion,
		DataFile:    filepath.Join(cfg.dataPath(), "devices.json"),
		Chevron:     template.HTML(chevronIcon),
		NoPublicMsg: "Set the public address in the plugin settings first.",
		Topics:      aboutTopics,
	}
	if u, err := url.Parse(d.PublicURL); err == nil && u.Host != "" {
		d.PublicHost = u.Host
	} else {
		d.PublicHost = d.PublicURL
	}

	sums := summaries(st, now)
	var busiest int64
	for _, s := range sums {
		busiest = max(busiest, s.Week)
	}
	var active, waiting, revoked int
	for i, s := range sums {
		switch s.Status {
		case "Active":
			active++
		case "Revoked":
			revoked++
		default:
			waiting++
		}
		meta := []string{s.Device.Command}
		if p := platformName(s.Device.Platform); p != "" {
			meta = append(meta, p)
		}
		if s.MostlyOn != "" {
			meta = append(meta, "mostly on "+s.MostlyOn)
		}
		r := deviceRow{
			I: i, ID: s.Device.ID, Name: s.Device.Name, Command: s.Device.Command,
			Meta: strings.Join(meta, " · "), Status: s.Status, PillClass: statusPill[s.Status],
			Revoked: s.Status == "Revoked",
		}
		if s.Device.LastUsedAt != nil {
			r.LastISO, r.LastText = iso(*s.Device.LastUsedAt), agoText(now.Sub(*s.Device.LastUsedAt))
		}
		if s.Week > 0 {
			r.HasWeek, r.WeekText = true, compactTokens(s.Week)
			r.WeekPct = int(math.Max(2, math.Round(float64(s.Week)*100/float64(busiest))))
			if s.Today > 0 {
				r.TodayText = compactTokens(s.Today)
			}
		}
		d.Rows = append(d.Rows, r)
	}
	d.Count = len(sums)
	d.RevokedCount = revoked
	var parts []string
	for _, p := range []struct {
		n    int
		what string
	}{{active, "active"}, {waiting, "waiting for first use"}, {revoked, "revoked"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.what))
		}
	}
	d.CountsLine = strings.Join(parts, " · ")
	if d.CountsLine == "" {
		d.CountsLine = "No devices yet"
	}

	for _, v := range st.Invites {
		r := inviteRow{ID: v.ID, Name: v.Name, Command: v.Command, Reinvite: v.DeviceID != ""}
		switch {
		case v.CanceledAt != nil:
			continue
		case v.UsedAt != nil:
			r.Status, r.Verb, r.AtISO, r.AtText = "Used", "used", iso(*v.UsedAt), agoText(now.Sub(*v.UsedAt))
		case !now.Before(v.ExpiresAt):
			r.Status, r.Verb, r.AtISO, r.AtText = "Expired", "expired", iso(v.ExpiresAt), agoText(now.Sub(v.ExpiresAt))
		default:
			r.AtISO, r.AtText = iso(v.CreatedAt), agoText(now.Sub(v.CreatedAt))
			r.ExpiresISO, r.LeftText = iso(v.ExpiresAt), leftText(v.ExpiresAt.Sub(now))
			d.Pending = append(d.Pending, r)
			continue
		}
		r.PillClass = statusPill[r.Status]
		d.Recent = append(d.Recent, r)
	}
	sort.SliceStable(d.Pending, func(i, j int) bool { return d.Pending[i].ExpiresISO < d.Pending[j].ExpiresISO })
	sort.SliceStable(d.Recent, func(i, j int) bool { return d.Recent[i].AtISO > d.Recent[j].AtISO })

	d.Legend = labelLegend(st)

	var b bytes.Buffer
	pageStart(&b)
	if err := appTemplate.Execute(&b, d); err != nil {
		b.Reset()
		pageStart(&b)
		b.WriteString(`<p class="notice bad">The page couldn't be drawn. Try Refresh.</p>`)
	}
	pageEnd(&b)
	return b.Bytes()
}

var appTemplate = template.Must(template.New("app").Funcs(template.FuncMap{
	"tabs":  func() any { return pageTabs },
	"lower": strings.ToLower,
}).Parse(appHTML))

const appHTML = `<header class="bar"><div class="bar-inner"><div class="brand"><span class="logo" aria-hidden="true"></span><div><h1>Device Invites</h1><div class="sub">Your devices that use this proxy</div></div></div>` +
	`<div class="actions"><button type="button" id="refresh" class="btn ghost refresh"><span class="dot" aria-hidden="true"></span>Refresh</button></div></div></header>` +
	`<div class="tabs" role="tablist" aria-label="Views">{{range $i, $t := tabs}}<button type="button" id="tab-{{$t.Key}}" role="tab" data-tab="{{$t.Key}}" aria-controls="view-{{$t.Key}}" aria-selected="{{if eq $i 0}}true{{else}}false{{end}}" tabindex="{{if eq $i 0}}0{{else}}-1{{end}}">{{$t.Label}}</button>{{end}}</div>` +

	// Devices
	`<div class="view" id="view-devices" role="tabpanel" aria-labelledby="tab-devices" data-view="devices">` +
	`<p class="notice bad" id="devices-msg" role="alert" hidden></p>` +
	`<div class="hero-wrap"><section class="hero" aria-label="Summary">` +
	`<div class="stack"><span class="big">{{.Count}}</span><span class="sub">{{if eq .Count 1}}device{{else}}devices{{end}}</span></div>` +
	`<div><div class="counts">{{.CountsLine}}</div>{{if ge .RevokedCount 2}}<div class="chips"><button type="button" class="btn ghost small" data-delete-revoked data-count="{{.RevokedCount}}">Delete all revoked</button></div>{{end}}<div class="chips">{{if .PublicURL}}<span class="chip"><span class="dot" aria-hidden="true"></span>Public address set</span><span class="chip">{{.PublicHost}}</span>{{else}}<span class="chip"><span class="dot off" aria-hidden="true"></span>No public address</span>{{end}}</div></div>` +
	`<button type="button" class="btn" data-goto="invite">＋ Invite a device</button>` +
	`</section></div>` +
	`<div class="table-wrap" role="region" aria-label="Devices"><table>` +
	`<thead><tr><th scope="col">Device</th><th scope="col">Last used</th><th scope="col">This week</th><th scope="col">Status</th><th scope="col"><span class="sr-only">Actions</span></th></tr></thead><tbody>` +
	`{{range .Rows}}<tr{{if .Revoked}} class="revoked"{{end}} style="--i:{{.I}}">` +
	`<th scope="row"><span class="name">{{.Name}}</span><span class="meta">{{.Meta}}</span></th>` +
	`<td data-label="Last used">{{if .LastISO}}<time datetime="{{.LastISO}}" data-ago>{{.LastText}}</time>{{else}}<span class="meta">Not yet</span>{{end}}</td>` +
	`<td data-label="This week">{{if .HasWeek}}<span><span class="num">{{.WeekText}}</span> tokens</span><span class="meter" aria-hidden="true"><i style="width:{{.WeekPct}}%"></i></span>{{if .TodayText}}<span class="meta">{{.TodayText}} today</span>{{end}}{{else}}<span class="meta">-</span>{{end}}</td>` +
	`<td class="st" data-label="Status"><span class="pill {{.PillClass}}">{{.Status}}</span></td>` +
	`<td class="act">{{if not .Revoked}}<span class="row-actions"><button type="button" class="btn ghost small" data-reinvite="{{.ID}}" data-name="{{.Name}}" data-command="{{.Command}}">Re-invite</button><button type="button" class="btn danger" data-revoke="{{.ID}}" data-name="{{.Name}}">Revoke</button></span>{{else}}<span class="row-actions"><button type="button" class="btn danger small" data-delete="{{.ID}}" data-name="{{.Name}}">Delete</button></span>{{end}}</td>` +
	`</tr>{{else}}<tr><td class="empty-row" colspan="5">No devices yet. Use Invite a device to add one.</td></tr>{{end}}` +
	`</tbody></table></div></div>` +

	// Invite
	`<div class="view" id="view-invite" role="tabpanel" aria-labelledby="tab-invite" data-view="invite" hidden>` +
	`<section class="card" aria-labelledby="invite-title"><h2 id="invite-title">Invite a device</h2>` +
	`<p class="note">Creates a link that works once and expires in 30 minutes. Open it on the computer you want to add.</p>` +
	`<p class="notice info" id="reinvite-note" hidden><span id="reinvite-text"></span> <button type="button" class="linkish" id="reinvite-exit">Invite a new device instead</button></p>` +
	`<form id="invite-form" class="form-row" novalidate><input type="hidden" id="invite-device" name="deviceId">` +
	`<div class="field"><label for="invite-name">Device name</label><input class="input" id="invite-name" name="name" maxlength="60" autocomplete="off" placeholder="Work laptop"></div>` +
	`<div class="field cmd-field"><label for="invite-command">Command</label><input class="input" id="invite-command" name="command" value="bolt" maxlength="32" autocomplete="off" autocapitalize="off" spellcheck="false"></div>` +
	`<button class="btn" id="create-link" type="submit"{{if not .PublicURL}} disabled aria-describedby="invite-off"{{end}}>Create link</button></form>` +
	`{{if not .PublicURL}}<p class="notice unused" id="invite-off">{{.NoPublicMsg}}</p>{{end}}` +
	`<p class="notice bad" id="invite-msg" role="alert" hidden></p>` +
	`<div id="ready"></div></section>` +
	`<section class="card" id="pending" aria-labelledby="pending-title"><h2 id="pending-title">Waiting to be used</h2>` +
	`{{range .Pending}}<div class="pending" data-id="{{.ID}}"><span><b>{{.Name}}</b>{{if .Reinvite}} <span class="chip">Re-invite</span>{{end}} · {{.Command}} · created <time datetime="{{.AtISO}}" data-ago="lower">{{lower .AtText}}</time></span>` +
	`<span class="pending-end"><span class="pill warn" data-expires="{{.ExpiresISO}}">{{.LeftText}}</span><button type="button" class="btn ghost small" data-cancel="{{.ID}}">Cancel</button></span></div>` +
	`{{else}}<p class="note">No links are waiting.</p>{{end}}` +
	`<p class="note">Used and expired links disappear from here. The device shows up on the Devices tab once its setup finishes.</p></section>` +
	`{{if .Recent}}<section class="card" aria-labelledby="recent-title"><h2 id="recent-title">Recent invites</h2>` +
	`{{range .Recent}}<div class="pending"><span><b>{{.Name}}</b>{{if .Reinvite}} <span class="chip">Re-invite</span>{{end}} · {{.Verb}} <time datetime="{{.AtISO}}" data-ago="lower">{{lower .AtText}}</time></span><span class="pill {{.PillClass}}">{{.Status}}</span></div>{{end}}` +
	`<p class="note">Kept for a day after they expire.</p></section>{{end}}` +
	`</div>` +

	// Tunnel
	`<div class="view" id="view-tunnel" role="tabpanel" aria-labelledby="tab-tunnel" data-view="tunnel" hidden>` +
	`<section class="card" aria-labelledby="tunnel-title"><h2 id="tunnel-title">Public address</h2>` +
	`{{if .PublicURL}}<p class="note">Invite links and devices reach this proxy at:</p><p class="mono addr">{{.PublicURL}}</p>` +
	`{{else}}<p class="notice unused">This proxy has no public address set, so invite links can't be made yet.</p>{{end}}` +
	`<p class="note">It comes from <b>public_url</b> in the plugin settings: open the <a href="/management.html#/plugins" data-panel="#/plugins" target="_top">Plugins page</a> and choose Edit config under Installed.</p>` +
	`<p class="note">Automatic setup arrives in a later version.</p></section></div>` +

	// About
	`<div class="view about-view" id="view-about" role="tabpanel" aria-labelledby="tab-about" data-view="about" hidden>` +
	`<section aria-labelledby="about-title"><h2 id="about-title">How it works</h2><div class="topics">` +
	`{{range .Topics}}<details class="topic"><summary>{{.Title}}{{$.Chevron}}</summary><p>{{.Text}}</p></details>{{end}}` +
	`</div></section>` +
	`<section class="about-settings" aria-labelledby="legend-title"><h2 id="legend-title">Account letters</h2>` +
	`<p class="meta">The Devices tab names accounts by letter. This is which account each letter means. Only you see this list.</p>` +
	`{{if .Legend}}<dl class="legend">{{range .Legend}}<div><dt><span class="rank">{{.Label}}</span></dt><dd>{{.Account}}</dd></div>{{end}}</dl>` +
	`{{else}}<p class="meta">No letters yet. An account gets one the first time a device's request goes to it.</p>{{end}}</section>` +
	`<section class="about-settings" aria-labelledby="plugin-title"><h2 id="plugin-title">This plugin</h2>` +
	`<p class="meta">Version {{.Version}}. Public address: {{if .PublicURL}}{{.PublicURL}}{{else}}not set{{end}}. Data file: <code>{{.DataFile}}</code></p>` +
	`<p class="meta">To change its settings, open the <a href="/management.html#/plugins" data-panel="#/plugins" target="_top">Plugins page</a> and choose Edit config under Installed.</p>` +
	`</section></div>`
