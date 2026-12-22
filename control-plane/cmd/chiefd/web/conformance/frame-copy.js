/* CDT-890 rework: the one frame-channel script. The frames (frame-ds.html,
   frame390.html) each host an iframe of the staged page and copy the geometry
   driver's channels out of it into the frame's own dump, so a single
   --dump-dom carries the measured rows AND the harness's own faults. Copying
   only #conf-geometry made a framed run silent on a page that faulted: the
   driver wrote its fault into the iframe's #conformance-error, the frame
   carried none of it, and the lane read the frame's empty channel as a clean
   measurement. The fault channel is therefore copied on every tick, whether or
   not the rows land — a page that faults before it measures is the case that
   must not pass. The page needs a moment to measure; the poll is bounded
   (400 × 25 ms) so a page that never measures leaves the row channel at
   "pending" and the lane fails closed. */
var f = document.getElementById("f");
var tries = 0;
function channel(id) {
  var text = "";
  try {
    var n = f.contentDocument.getElementById(id);
    if (n) text = n.textContent;
  } catch (err) { text = ""; }
  return text;
}
function copy() {
  tries += 1;
  var fault = channel("conformance-error");
  if (fault) {
    document.getElementById("conformance-error").textContent = fault;
  }
  var rows = channel("conf-geometry");
  if (rows && rows !== "pending") {
    document.getElementById("conf-geometry").textContent = rows;
    return;
  }
  if (tries < 400) setTimeout(copy, 25);
}
f.addEventListener("load", copy);
