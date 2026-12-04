import fs from "node:fs";
import assert from "node:assert/strict";

const script = fs.readFileSync(process.argv[2] || new URL("static/tags.js", import.meta.url), "utf8");

class El {
  constructor(tag) {
    this.tagName = tag.toUpperCase();
    this.children = [];
    this.attrs = {};
    this.listeners = {};
    this.textContent = "";
    this.hidden = false;
    this.required = false;
    this.value = "";
    this.id = "";
    this.focused = false;
  }
  setAttribute(k, v) { this.attrs[k] = v; }
  getAttribute(k) { return this.attrs[k] ?? null; }
  removeAttribute(k) { delete this.attrs[k]; }
  hasAttribute(k) { return k in this.attrs; }
  addEventListener(type, fn) { this.listeners[type] = fn; }
  append(...kids) { this.children.push(...kids); }
  replaceChildren(...kids) { this.children = kids; }
  after(...els) { this.siblings = els; }
  focus() { this.focused = true; }
}

const form = new El("form");
const field = new El("input");
field.id = "runner-labels";
field.value = "linux, amd64";
field.required = true;
field.form = form;
field.setAttribute("list", "known-labels");
field.setAttribute("aria-describedby", "runner-labels-help");
globalThis.document = {
  querySelectorAll: (sel) => (sel === "input[data-tags]" ? [field] : []),
  createElement: (tag) => new El(tag),
};
new Function(script)();

const [tags, entry] = field.siblings;
const shown = () => tags.children.map((t) => t.children[0].textContent);
const key = (k) => {
  let prevented = false;
  entry.listeners.keydown({ key: k, preventDefault: () => { prevented = true; } });
  return prevented;
};

assert.equal(field.type, "hidden", "the field the form sends is hidden whatever the page's styles say of inputs");
assert.equal(field.required, false, "a hidden field never blocks the submit with no message");
assert.equal(entry.id, "runner-labels", "the label of the field now names what is typed into");
assert.equal(entry.getAttribute("list"), "known-labels", "what is typed is offered the labels known");
assert.equal(entry.getAttribute("aria-describedby"), "runner-labels-help");
assert.deepEqual(shown(), ["linux", "amd64"], "each label is a tag");

entry.value = "arm64";
assert.equal(key("Enter"), true, "Enter adds the label and does not submit");
assert.deepEqual(shown(), ["linux", "amd64", "arm64"]);
assert.equal(field.value, "linux,amd64,arm64", "the form sends the labels comma-separated");
assert.equal(entry.value, "");

entry.value = "gpu";
assert.equal(key(","), true, "a comma adds the label too");
entry.value = "linux";
key("Enter");
assert.deepEqual(shown(), ["linux", "amd64", "arm64", "gpu"], "a label is there once");

assert.equal(key("Enter"), false, "Enter with nothing typed submits the form");

const remove = tags.children[0].children[1];
assert.equal(remove.textContent, "x");
assert.equal(remove.getAttribute("aria-label"), "Remove linux", "the x says what it removes");
let stopped = false;
remove.listeners.click({ stopPropagation: () => { stopped = true; } });
assert.equal(stopped, true, "the click on a tag that is gone does not close the form");
assert.deepEqual(shown(), ["amd64", "arm64", "gpu"]);
assert.equal(entry.focused, true, "the keyboard lands on the entry after a removal");

key("Backspace");
assert.deepEqual(shown(), ["amd64", "arm64"], "Backspace with nothing typed removes the last label");
entry.value = "x";
key("Backspace");
assert.deepEqual(shown(), ["amd64", "arm64"], "Backspace while typing only edits the text");

entry.value = "mac";
form.listeners.submit({});
assert.equal(field.value, "amd64,arm64,mac", "what was typed and not added yet is sent");

for (const t of shown()) tags.children[0].children[1].listeners.click({ stopPropagation() {} });
assert.equal(field.value, "");
assert.equal(entry.required, true, "with no label left the entry asks for one");
entry.value = "linux";
entry.listeners.change();
assert.equal(entry.required, false);
assert.deepEqual(shown(), ["linux"], "a label picked from the offer is added");

console.log("tags.js: ok");
