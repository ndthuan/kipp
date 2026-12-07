import fs from "node:fs";
import assert from "node:assert/strict";

const script = fs.readFileSync(process.argv[2] || new URL("static/lists.js", import.meta.url), "utf8");

class El {
  constructor(tag) {
    this.tagName = tag.toUpperCase();
    this.children = [];
    this.attrs = {};
    this.listeners = {};
    this.textContent = "";
    this.hidden = false;
    this.value = "";
    this.dataset = {};
    this.focused = false;
  }
  setAttribute(k, v) { this.attrs[k] = v; }
  getAttribute(k) { return this.attrs[k] ?? null; }
  addEventListener(type, fn) { this.listeners[type] = fn; }
  append(...kids) { this.children.push(...kids); }
  replaceChildren(...kids) { this.children = kids; }
  after(...els) { this.siblings = els; }
  focus() { this.focused = true; }
}

const field = new El("textarea");
field.dataset.list = "a domain";
field.value = "id.example\n\n team.example \n";
globalThis.document = {
  querySelectorAll: (sel) => (sel === "textarea[data-list]" ? [field] : []),
  createElement: (tag) => new El(tag),
};
new Function(script)();

const [tags, row] = field.siblings;
const [entry, add] = row.children;
const shown = () => tags.children.map((t) => t.children[0].textContent);

assert.equal(field.hidden, true, "the field the form sends is hidden");
assert.deepEqual(shown(), ["id.example", "team.example"], "each line is a tag, blank ones left out");
assert.equal(entry.getAttribute("aria-label"), "Add a domain", "the entry says what it adds");

entry.value = " other.example ";
add.listeners.click();
assert.equal(field.value, "id.example\nteam.example\nother.example", "adding puts a line in the field");
assert.equal(entry.value, "", "the entry is emptied");
assert.deepEqual(shown(), ["id.example", "team.example", "other.example"]);

entry.value = "id.example";
add.listeners.click();
assert.deepEqual(shown(), ["id.example", "team.example", "other.example"], "a value already there is not added twice");

let prevented = false;
entry.value = "last.example";
entry.listeners.keydown({ key: "Enter", preventDefault: () => { prevented = true; } });
assert.equal(prevented, true, "Enter adds and does not send the form");
assert.deepEqual(shown(), ["id.example", "team.example", "other.example", "last.example"]);
entry.listeners.keydown({ key: "a", preventDefault: () => { throw new Error("a letter was stopped"); } });

const remove = tags.children[1].children[1];
assert.equal(remove.textContent, "x");
assert.equal(remove.getAttribute("aria-label"), "Remove team.example", "the x says what it removes");
let stopped = false;
remove.listeners.click({ stopPropagation: () => { stopped = true; } });
assert.equal(stopped, true, "the click on a tag that is gone does not close the form");
assert.equal(field.value, "id.example\nother.example\nlast.example", "the x takes its line out");
assert.equal(entry.focused, true, "the keyboard lands on the entry after a removal");

console.log("lists.js: ok");
