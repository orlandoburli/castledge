package app

import "time"

// timeTicker returns a ticker for the event stream.
//
// The interval is a second: fast enough that the UI feels live, slow
// enough that an idle app does not chatter.
func timeTicker() *time.Ticker {
	return time.NewTicker(time.Second)
}

// indexHTML is the placeholder web UI.
//
// It is embedded rather than served from disk so the binary stays a single
// self-contained file. The full UI arrives in a later phase; this proves
// the server, the API, and the device list work end to end.
var indexHTML = []byte(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>StreamCast</title>
<style>
  :root { color-scheme: dark; }
  body {
    margin: 0;
    font: 15px/1.5 ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif;
    background: #11131a;
    color: #e6e8ef;
  }
  header {
    padding: 20px 24px 12px;
    border-bottom: 1px solid #262a36;
  }
  h1 { margin: 0; font-size: 18px; font-weight: 600; letter-spacing: .01em; }
  main { padding: 20px 24px; }
  table { border-collapse: collapse; width: 100%; max-width: 900px; }
  th, td {
    text-align: left;
    padding: 9px 12px;
    border-bottom: 1px solid #21242e;
  }
  th { color: #9aa2b8; font-weight: 500; font-size: 13px; }
  td.name { font-weight: 500; }
  .muted { color: #79809a; }
  .pill {
    display: inline-block;
    padding: 1px 8px;
    border-radius: 999px;
    background: #1d2230;
    color: #9aa2b8;
    font-size: 12px;
  }
  .empty { color: #79809a; margin-top: 8px; }
  a { color: #7aa2f7; }
</style>
</head>
<body>
<header><h1>StreamCast</h1></header>
<main>
  <div id="devices">Looking for devices…</div>
</main>
<script>
async function refresh() {
  const el = document.getElementById('devices');
  try {
    const res = await fetch('/api/v1/devices');
    const data = await res.json();
    const devices = data.devices || [];
    if (!devices.length) {
      el.innerHTML = '<div class="empty">No devices found yet.</div>' +
        '<div class="empty">Samsung TVs ignore SSDP searches and only broadcast ' +
        'NOTIFY messages — turn the TV on and wait a moment.</div>';
      return;
    }
    const rows = devices.map(d =>
      '<tr><td class="name">' + escapeHTML(d.name) + '</td>' +
      '<td>' + escapeHTML(d.manufacturer || '') + '</td>' +
      '<td>' + escapeHTML(d.model || '') + '</td>' +
      '<td>' + escapeHTML(d.address) + '</td>' +
      '<td><span class="pill">' + escapeHTML(d.protocol) + '</span></td>' +
      '<td class="muted">' + escapeHTML(d.state) + '</td></tr>').join('');
    el.innerHTML = '<table><thead><tr><th>Name</th><th>Manufacturer</th>' +
      '<th>Model</th><th>Address</th><th>Protocol</th><th>State</th></tr></thead>' +
      '<tbody>' + rows + '</tbody></table>';
  } catch (e) {
    el.innerHTML = '<div class="empty">Could not reach the API.</div>';
  }
}
function escapeHTML(s) {
  return String(s == null ? '' : s).replace(/[&<>"']/g, c => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
  }[c]));
}
refresh();
setInterval(refresh, 3000);
</script>
</body>
</html>
`)
