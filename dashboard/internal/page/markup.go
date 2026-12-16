package page

import (
	"html/template"
	"strings"
)

const lightColors = `:root {
  color-scheme: light;
  --ds-bg: #FFFFFF;
  --ds-bg-subtle: #F6F7F8;
  --ds-surface: #FFFFFF;
  --ds-border: #D8DBDF;
  --ds-text: #001426;
  --ds-text-muted: #6B7078;
  --ds-link: #006764;
  --ds-focus: #0E9F9A;
  --ds-selected-bg: #EDFAF9;
  --ds-success: #006C2F;
  --ds-success-bg: #EFFAF0;
  --ds-warning: #795000;
  --ds-error: #C92928;
  --ds-error-bg: #FFF4F2;
  --ds-info: #0072C5;
  --ds-font-sans: "Geist", system-ui, sans-serif;
  --ds-font-mono: "Geist Mono", ui-monospace, monospace;
  --ds-radius-sm: 6px;
  --ds-radius-lg: 12px;
  --ds-radius-full: 999px;
  --ready: var(--ds-success);
  --loading: var(--ds-info);
  --unavailable: var(--ds-error);
  --stale: var(--ds-warning);
  --unknown: var(--ds-text-muted);
  --chart-1: #1E5E8D;
  --chart-2: #0E9F9A;
  --chart-3: #7E6FFF;
  --chart-4: #9CC8EE;
  --chart-5: #88D2CE;
  --chart-other: #A0A5AC;
  --rate-success: var(--ds-success);
  --rate-failure: var(--ds-error);
  --rate-rejected: #B77B00;
  --rate-canceled: #498FC7;
  --rate-backend: #FF7266;
  --rate-other: #A0A5AC;
}
`

// darkColors are the dark theme values. They apply when the dark theme is chosen,
// or when no theme is chosen and the browser prefers dark.
const darkColors = `  color-scheme: dark;
  --ds-bg: #001426;
  --ds-bg-subtle: #0A1622;
  --ds-surface: #0F1D2B;
  --ds-border: #22344A;
  --ds-text: #F6F7F8;
  --ds-text-muted: #BFC3C8;
  --ds-link: #88D2CE;
  --ds-focus: #48B9B3;
  --ds-selected-bg: #152536;
  --ds-success: #61BC77;
  --ds-success-bg: #0E2A22;
  --ds-warning: #D79626;
  --ds-error: #FF7266;
  --ds-error-bg: #33191B;
  --ds-info: #52A9FE;
  --chart-1: #6EABDD;
  --chart-2: #48B9B3;
  --chart-3: #9A96FF;
  --chart-4: #C2DFF8;
  --chart-5: #B7E6E2;
  --chart-other: #848A92;
  --rate-rejected: #D79626;
  --rate-canceled: #6EABDD;
  --rate-backend: #FFA89E;
  --rate-other: #848A92;
`

const stylesheet = lightColors + `:root[data-theme="dark"] {
` + darkColors + `}
@media (prefers-color-scheme: dark) {
  :root:not([data-theme="light"]) {
` + darkColors + `  }
}
body {
  margin: 0;
  background: var(--ds-bg);
  color: var(--ds-text);
  font-family: var(--ds-font-sans);
  font-size: 14px;
  line-height: 22px;
}
.shell {
  display: flex;
  align-items: stretch;
  min-height: 100vh;
}
.sidebar {
  display: flex;
  flex-direction: column;
  gap: 2px;
  width: 232px;
  flex: none;
  box-sizing: border-box;
  padding: 16px 12px;
  background: var(--ds-bg-subtle);
  border-right: 1px solid var(--ds-border);
}
.brand {
  margin: 0 0 12px;
  padding: 4px 12px 12px;
  border-bottom: 1px solid var(--ds-border);
  font-size: 16px;
  line-height: 24px;
  font-weight: 600;
  letter-spacing: -0.01em;
}
a.nav {
  display: block;
  padding: 7px 12px;
  border-radius: var(--ds-radius-sm);
  color: var(--ds-text-muted);
  text-decoration: none;
}
a.nav:hover {
  color: var(--ds-text);
  background: var(--ds-surface);
}
a.nav.active {
  background: var(--ds-selected-bg);
  color: var(--ds-text);
  font-weight: 600;
}
.theme {
  margin-top: auto;
  padding: 12px 12px 0;
  border-top: 1px solid var(--ds-border);
}
.theme-label {
  margin: 0 0 6px;
  color: var(--ds-text-muted);
  font-size: 12px;
  line-height: 16px;
}
.theme-options {
  display: flex;
  gap: 2px;
  padding: 2px;
  border: 1px solid var(--ds-border);
  border-radius: var(--ds-radius-sm);
  background: var(--ds-surface);
}
a.theme-option {
  flex: 1;
  padding: 3px 8px;
  border-radius: 4px;
  color: var(--ds-text-muted);
  font-size: 13px;
  line-height: 20px;
  text-align: center;
  text-decoration: none;
}
a.theme-option:hover {
  color: var(--ds-text);
}
a.theme-option.active {
  background: var(--ds-selected-bg);
  color: var(--ds-text);
  font-weight: 600;
}
a:focus-visible {
  outline: 2px solid var(--ds-focus);
  outline-offset: 2px;
}
main {
  flex: 1;
  min-width: 0;
  padding: 24px 32px 40px;
}
main a {
  color: var(--ds-link);
  text-underline-offset: 3px;
}
h1 {
  margin: 0 0 4px;
  font-size: 28px;
  line-height: 36px;
  font-weight: 600;
  letter-spacing: -0.02em;
}
h2 {
  margin: 0 0 8px;
  font-size: 16px;
  line-height: 24px;
  font-weight: 600;
  letter-spacing: -0.01em;
}
.fresh, .section-note, .unit {
  margin: 0 0 16px;
  color: var(--ds-text-muted);
  font-size: 14px;
}
.card {
  margin: 0 0 16px;
  padding: 24px;
  background: var(--ds-surface);
  border: 1px solid var(--ds-border);
  border-radius: var(--ds-radius-lg);
}
.card.unknown,
.unknown {
  color: var(--unknown);
}
.card.unknown a {
  color: var(--unknown);
}
.stale {
  color: var(--stale);
}
.state-ready {
  color: var(--ready);
  font-weight: 600;
}
.state-loading {
  color: var(--loading);
  font-weight: 600;
}
.state-unavailable {
  color: var(--unavailable);
  font-weight: 600;
}
dt, th {
  color: var(--ds-text-muted);
}
dl {
  display: grid;
  grid-template-columns: 11rem 1fr;
  gap: 8px 16px;
  align-items: center;
  margin: 0 0 24px;
}
dt, dd {
  margin: 0;
}
table {
  width: 100%;
  border-collapse: collapse;
}
.table-wrap {
  overflow-x: auto;
  border: 1px solid var(--ds-border);
  border-radius: var(--ds-radius-lg);
  background: var(--ds-surface);
}
.card .table-wrap {
  border: 0;
  border-radius: 0;
}
.table-wrap table {
  width: max-content;
  min-width: 100%;
}
th, td {
  padding: 12px 16px;
  border-bottom: 1px solid var(--ds-border);
  text-align: left;
  vertical-align: top;
}
th {
  padding: 10px 16px;
  background: var(--ds-bg-subtle);
  font-size: 12px;
  line-height: 16px;
  font-weight: 500;
}
tbody tr:last-child td {
  border-bottom: 0;
}
tbody tr:hover td {
  background: var(--ds-bg-subtle);
}
.stats {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(11rem, 1fr));
  gap: 16px;
  margin: 0 0 24px;
}
.stat {
  padding: 16px 20px;
  background: var(--ds-surface);
  border: 1px solid var(--ds-border);
  border-radius: var(--ds-radius-lg);
}
.stat-label {
  margin: 0;
  font-family: var(--ds-font-mono);
  color: var(--ds-text-muted);
  font-size: 12px;
  line-height: 16px;
  font-weight: 500;
  letter-spacing: 0.08em;
  text-transform: uppercase;
}
.stat-value {
  margin: 8px 0 0;
  font-family: var(--ds-font-mono);
  font-size: 20px;
  line-height: 28px;
  white-space: nowrap;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}
.charts {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
  margin: 0 0 16px;
}
.chart {
  margin: 0;
}
.versions {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 16px;
  margin: 0 0 16px;
}
.versions > .card {
  margin: 0;
}
.version p:not(.counts) {
  margin: 0 0 8px;
}
.counts {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 0 0 12px;
}
.counts .chip {
  margin: 0;
}
.filter {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
  margin: 0 0 16px;
}
a.chip, span.chip {
  display: inline-flex;
  align-items: center;
  box-sizing: border-box;
  height: 24px;
  margin: 0 4px 4px 0;
  padding: 0 10px;
  border-radius: var(--ds-radius-full);
  background: var(--ds-bg-subtle);
  color: var(--ds-text-muted);
  font-size: 12px;
  line-height: 16px;
  font-weight: 600;
  white-space: nowrap;
  text-decoration: none;
  vertical-align: middle;
}
a.chip:hover {
  color: var(--ds-text);
  background: var(--ds-border);
}
span.chip.chip-on {
  background: var(--ds-success-bg);
  color: var(--ds-success);
}
a.chip.chip-on {
  background: var(--ds-selected-bg);
  color: var(--ds-link);
}
span.chip.chip-off {
  background: var(--ds-error-bg);
  color: var(--ds-error);
}
span.chip.unknown {
  color: var(--unknown);
}
.legend {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 16px;
  margin: 12px 0 0;
  padding: 0;
  list-style: none;
  color: var(--ds-text);
  font-size: 13px;
}
.legend li::before {
  content: "";
  display: inline-block;
  width: 16px;
  height: 4px;
  margin: 0 6px 3px 0;
  border-radius: 2px;
  background: var(--chart-other);
}
.plot {
  width: 100%;
  height: auto;
  display: block;
}
.plot .grid {
  stroke: var(--ds-border);
  stroke-width: 1;
}
.plot .axis {
  fill: var(--ds-text-muted);
  font-family: var(--ds-font-mono);
  font-size: 11px;
}
.plot .model-0 { stroke: var(--chart-1); fill: none; stroke-width: 2; }
.plot .model-1 { stroke: var(--chart-2); fill: none; stroke-width: 2; }
.plot .model-2 { stroke: var(--chart-3); fill: none; stroke-width: 2; }
.plot .model-3 { stroke: var(--chart-4); fill: none; stroke-width: 2; }
.plot .model-4 { stroke: var(--chart-5); fill: none; stroke-width: 2; }
.plot .model-5 { stroke: var(--chart-1); fill: none; stroke-width: 2; stroke-dasharray: 6 4; }
.plot .model-6 { stroke: var(--chart-2); fill: none; stroke-width: 2; stroke-dasharray: 6 4; }
.plot .model-7 { stroke: var(--chart-3); fill: none; stroke-width: 2; stroke-dasharray: 6 4; }
.plot .model-8 { stroke: var(--chart-4); fill: none; stroke-width: 2; stroke-dasharray: 6 4; }
.plot .model-9 { stroke: var(--chart-5); fill: none; stroke-width: 2; stroke-dasharray: 6 4; }
.plot .model-other { stroke: var(--chart-other); fill: none; stroke-width: 2; }
.plot circle.model-0 { fill: var(--chart-1); stroke: none; }
.plot circle.model-1 { fill: var(--chart-2); stroke: none; }
.plot circle.model-2 { fill: var(--chart-3); stroke: none; }
.plot circle.model-3 { fill: var(--chart-4); stroke: none; }
.plot circle.model-4 { fill: var(--chart-5); stroke: none; }
.plot circle.model-5 { fill: var(--chart-1); stroke: none; }
.plot circle.model-6 { fill: var(--chart-2); stroke: none; }
.plot circle.model-7 { fill: var(--chart-3); stroke: none; }
.plot circle.model-8 { fill: var(--chart-4); stroke: none; }
.plot circle.model-9 { fill: var(--chart-5); stroke: none; }
.plot circle.model-other { fill: var(--chart-other); stroke: none; }
.legend .model-0::before { background: var(--chart-1); }
.legend .model-1::before { background: var(--chart-2); }
.legend .model-2::before { background: var(--chart-3); }
.legend .model-3::before { background: var(--chart-4); }
.legend .model-4::before { background: var(--chart-5); }
.legend .model-5::before { background: repeating-linear-gradient(90deg, var(--chart-1) 0 6px, transparent 6px 9px); }
.legend .model-6::before { background: repeating-linear-gradient(90deg, var(--chart-2) 0 6px, transparent 6px 9px); }
.legend .model-7::before { background: repeating-linear-gradient(90deg, var(--chart-3) 0 6px, transparent 6px 9px); }
.legend .model-8::before { background: repeating-linear-gradient(90deg, var(--chart-4) 0 6px, transparent 6px 9px); }
.legend .model-9::before { background: repeating-linear-gradient(90deg, var(--chart-5) 0 6px, transparent 6px 9px); }
.legend .model-other::before { background: var(--chart-other); }
.plot .rate-success { stroke: var(--rate-success); fill: none; stroke-width: 2; }
.plot .rate-failure { stroke: var(--rate-failure); fill: none; stroke-width: 2; }
.plot .rate-rejected { stroke: var(--rate-rejected); fill: none; stroke-width: 2; }
.plot .rate-canceled { stroke: var(--rate-canceled); fill: none; stroke-width: 2; }
.plot .rate-backend { stroke: var(--rate-backend); fill: none; stroke-width: 2; }
.plot .rate-other { stroke: var(--rate-other); fill: none; stroke-width: 2; }
.plot circle.rate-success { fill: var(--rate-success); stroke: none; }
.plot circle.rate-failure { fill: var(--rate-failure); stroke: none; }
.plot circle.rate-rejected { fill: var(--rate-rejected); stroke: none; }
.plot circle.rate-canceled { fill: var(--rate-canceled); stroke: none; }
.plot circle.rate-backend { fill: var(--rate-backend); stroke: none; }
.plot circle.rate-other { fill: var(--rate-other); stroke: none; }
.legend .rate-success::before { background: var(--rate-success); }
.legend .rate-failure::before { background: var(--rate-failure); }
.legend .rate-rejected::before { background: var(--rate-rejected); }
.legend .rate-canceled::before { background: var(--rate-canceled); }
.legend .rate-backend::before { background: var(--rate-backend); }
.legend .rate-other::before { background: var(--rate-other); }
@media (max-width: 1100px) {
  .versions { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 900px) {
  .shell { display: block; }
  .sidebar {
    flex-direction: row;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
    width: auto;
    border-right: 0;
    border-bottom: 1px solid var(--ds-border);
  }
  .brand {
    margin: 0;
    padding: 0 8px 0 12px;
    border-bottom: 0;
  }
  .theme {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0 0 0 auto;
    padding: 0;
    border-top: 0;
  }
  .theme-label { margin: 0; }
  main { padding: 20px 16px 32px; }
  dl { grid-template-columns: 1fr; }
  .charts { grid-template-columns: 1fr; }
}
@media (max-width: 700px) {
  .versions { grid-template-columns: 1fr; }
}
`

const markup = `
{{define "top"}}<!DOCTYPE html>
<html lang="en"{{if .Theme}} data-theme="{{.Theme}}"{{end}}>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="10">
<title>{{.Title}}</title>
<style>
/*STYLE*/
</style>
</head>
<body>
<div class="shell">
<nav class="sidebar">
<p class="brand">Inference</p>
<a class="nav{{if .NodesActive}} active{{end}}" href="/nodes">Nodes</a>
<a class="nav{{if .ModelsActive}} active{{end}}" href="/models">Models</a>
<div class="theme" role="group" aria-labelledby="theme-label">
<p class="theme-label" id="theme-label">Theme</p>
<div class="theme-options">{{range .Themes}}<a class="theme-option{{if .Active}} active{{end}}" href="{{.Href}}"{{if .Active}} aria-current="true"{{end}}>{{.Label}}</a>{{end}}</div>
</div>
</nav>
{{end}}

{{define "bottom"}}</div>
</body>
</html>
{{end}}

{{define "status"}}{{if .Notice}}<p>{{.Notice}}</p>{{end}}{{end}}

{{define "nodes"}}{{template "top" .}}<main>
<h1>Nodes</h1>
<p class="fresh">Refreshes every 10 seconds.</p>
<p class="section-note">Last 15 minutes.</p>
{{template "status" .}}
{{if .Empty}}<p>No engines.</p>{{end}}
{{range .Nodes}}<article class="card{{if .Unknown}} unknown{{end}}">
<h2>{{.Title}}</h2>
<div class="table-wrap"><table>
<thead><tr><th>Engine</th><th>Status</th><th>Requests/s</th><th>Error</th><th>Slowest request</th><th>Queue depth</th></tr></thead>
<tbody>
{{range .Engines}}<tr class="engine"><td><a href="/engines/{{.ServerID}}">{{.Label}}</a></td><td>{{range .Chips}}<span class="chip {{if .On}}chip-on{{else}}chip-off{{end}}">{{.Label}}</span> {{end}}</td><td>{{if .Requests.Known}}{{.Requests.Text}}{{else}}<span class="unknown">unknown</span>{{end}}</td><td{{if .Errors.Bad}} class="state-unavailable"{{end}}>{{if .Errors.Known}}{{.Errors.Text}}{{else}}<span class="unknown">unknown</span>{{end}}</td><td>{{if .Slowest.Known}}{{.Slowest.Text}}{{else}}<span class="unknown">unknown</span>{{end}}</td><td>{{.Pending}}</td></tr>
{{end}}</tbody>
</table></div>
</article>
{{end}}</main>
{{template "bottom" .}}{{end}}

{{define "models"}}{{template "top" .}}<main>
<h1>Models</h1>
<p class="fresh">Refreshes every 10 seconds.</p>
<p class="section-note">Last 15 minutes.</p>
{{template "status" .}}
{{if .Empty}}<p>No engines.</p>{{else}}<div class="table-wrap"><table>
<thead><tr><th>Model</th><th>State</th><th>Engines</th><th>Requests/s</th><th>Error</th><th>Request</th><th>Queue</th><th>Compute</th><th>Queue depth</th></tr></thead>
<tbody>
{{range .Rows}}<tr class="model"><td>{{.Name}}</td><td><span class="{{.Class}}">{{.State}}</span></td><td>{{range .Engines}}<a href="/engines/{{.ServerID}}">{{.ServerID}}</a> {{end}}</td><td>{{if .Requests.Known}}{{.Requests.Text}}{{else}}<span class="unknown">unknown</span>{{end}}</td><td{{if .Errors.Bad}} class="state-unavailable"{{end}}>{{if .Errors.Known}}{{.Errors.Text}}{{else}}<span class="unknown">unknown</span>{{end}}</td><td>{{if .Request.Known}}{{.Request.Text}}{{else}}<span class="unknown">unknown</span>{{end}}</td><td>{{if .Queue.Known}}{{.Queue.Text}}{{else}}<span class="unknown">unknown</span>{{end}}</td><td>{{if .Compute.Known}}{{.Compute.Text}}{{else}}<span class="unknown">unknown</span>{{end}}</td><td>{{.Pending}}</td></tr>
{{end}}</tbody>
</table></div>
{{end}}</main>
{{template "bottom" .}}{{end}}

{{define "engine"}}{{template "top" .}}<main>
<p class="fresh">Refreshes every 10 seconds.</p>
{{template "status" .}}
{{if eq .Kind "stale"}}<h1 class="stale">This engine is stale.</h1>
{{else if eq .Kind "unknown"}}<h1 class="unknown">This engine is unknown.</h1>
{{else}}<h1>{{.Body.Heading}}</h1>
{{if .Body.Fresh}}<p class="fresh">Last snapshot {{.Body.Fresh}}</p>{{end}}
<dl>
<dt>Server id</dt><dd>{{.Body.ServerID}}</dd>
<dt>Node</dt><dd{{if .Body.NodeUnknown}} class="unknown"{{end}}>{{.Body.Node}}</dd>
<dt>Application</dt><dd{{if .Body.ApplicationUnknown}} class="unknown"{{end}}>{{.Body.Application}}</dd>
<dt>Live</dt><dd><span class="chip {{if .Body.Live}}chip-on{{else}}chip-off{{end}}">Live</span></dd>
<dt>Ready</dt><dd><span class="chip {{if .Body.Ready}}chip-on{{else}}chip-off{{end}}">Ready</span></dd>
<dt>NATS connected</dt><dd><span class="chip {{if .Body.NATS}}chip-on{{else}}chip-off{{end}}">NATS</span></dd>
<dt>ONNX Runtime</dt><dd>{{if .Body.RuntimeKnown}}<span class="chip">{{.Body.Runtime}}</span>{{else}}<span class="chip unknown">unknown</span>{{end}}</dd>
<dt>Execution providers</dt><dd>{{if .Body.Providers}}{{range .Body.Providers}}<span class="chip">{{.}}</span> {{end}}{{else}}<span class="chip unknown">unknown</span>{{end}}</dd>
</dl>
<section class="stats">
{{range .Body.Stats}}<article class="stat"><p class="stat-label">{{.Label}}</p><p class="stat-value{{if not .Known}} unknown{{else if .Bad}} state-unavailable{{end}}">{{.Text}}</p></article>
{{end}}</section>
{{if .Body.Filters}}<p class="filter">{{range .Body.Filters}}<a class="chip{{if .Active}} chip-on{{end}}" href="{{.Href}}">{{.Label}}</a>{{end}}</p>{{end}}
<p class="section-note">Last 15 minutes.</p>
<div class="charts">
{{range .Body.Charts}}<section class="card chart">
<h2>{{.Title}}</h2>
<p class="unit">{{.Unit}}</p>
{{if .Empty}}<p class="unknown">{{.Empty}}</p>{{else}}{{.SVG}}
<ul class="legend">{{range .Legend}}<li class="{{.Class}}">{{.Label}}</li>{{end}}</ul>{{end}}
</section>
{{end}}</div>
<div class="versions">
{{range .Body.Models}}<section class="card version">
<h2>{{.Name}}</h2>
<p><span class="chip">version:{{.Version}}</span></p>
<p>Queue depth {{.Pending}}</p>
<p class="counts"><span class="chip{{if gt .Success 0}} chip-on{{end}}">Success {{.Success}}</span><span class="chip{{if gt .Rejected 0}} chip-off{{end}}">REJECTED {{.Rejected}}</span><span class="chip{{if gt .Canceled 0}} chip-off{{end}}">CANCELED {{.Canceled}}</span><span class="chip{{if gt .Backend 0}} chip-off{{end}}">BACKEND {{.Backend}}</span><span class="chip{{if gt .Other 0}} chip-off{{end}}">OTHER {{.Other}}</span><span class="chip{{if gt .Failures 0}} chip-off{{end}}">Failures {{.Failures}}</span></p>
<p{{if not .BatchKnown}} class="unknown"{{end}}>Average batch size {{.Batch}}</p>
<p>State <span class="{{.StateClass}}">{{.State}}</span></p>
{{if .Reason}}<p>Reason {{.Reason}}</p>{{end}}
<p{{if not .RateKnown}} class="unknown"{{end}}>Request rate {{.Rate}}</p>
<p{{if not .RequestKnown}} class="unknown"{{end}}>Request latency {{.Request}}</p>
<p{{if not .QueueKnown}} class="unknown"{{end}}>Queue latency {{.QueueLatency}}</p>
<p{{if not .ComputeKnown}} class="unknown"{{end}}>Compute latency {{.ComputeText}}</p>
</section>
{{end}}</div>
{{end}}</main>
{{template "bottom" .}}{{end}}
`

var views = template.Must(template.New("views").Parse(strings.Replace(markup, "/*STYLE*/", stylesheet, 1)))
