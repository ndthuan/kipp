importScripts("loglines.js");

let patterns = [];

self.onmessage = (e) => {
  if (e.data.spec) {
    patterns = compileRules(e.data.spec).match;
    return;
  }
  self.postMessage({ id: e.data.id, hit: patterns.some((re) => re.test(e.data.text)) });
};
