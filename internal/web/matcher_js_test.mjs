import fs from "node:fs";

const read = (name) => fs.readFileSync(new URL("static/" + name, import.meta.url), "utf8");

function check(ok, what) {
  if (!ok) {
    console.error("matcher.js: FAILED: " + what);
    process.exit(1);
  }
}

const imported = [];
const posted = [];
const self = { postMessage: (m) => posted.push(m) };
const importScripts = (url) => imported.push(url);
new Function("self", "importScripts", read("loglines.js") + "\n" + read("matcher.js"))(self, importScripts);

check(imported.length === 1 && imported[0] === "loglines.js", "the worker reads the rules of the page beside it, got " + JSON.stringify(imported));
check(typeof self.onmessage === "function", "the worker listens");
self.onmessage({ data: { id: 1, text: "--- FAIL: TestX" } });
check(posted.length === 1 && posted[0].id === 1 && posted[0].hit === false, "with no patterns yet nothing is a hit, got " + JSON.stringify(posted));
self.onmessage({ data: { spec: { match: ["^--- FAIL:", "(?i)^panic: ", "a(b"], builtin: false } } });
check(posted.length === 1, "the patterns are taken without an answer");
const ask = (id, text) => {
  self.onmessage({ data: { id, text } });
  return posted[posted.length - 1];
};
check(ask(2, "--- FAIL: TestX (0.00s)").hit && posted[1].id === 2, "a line a pattern matches is a hit, answered with its id");
check(ask(3, "PANIC: boom").hit, "a leading (?i) ignores case");
check(!ask(4, "error: x").hit, "the worker answers for match: only, the page keeps the built-in rules");
check(!ask(5, "ok").hit && posted[posted.length - 1].id === 5, "a line no pattern matches is answered too");

console.log("matcher.js: ok");
