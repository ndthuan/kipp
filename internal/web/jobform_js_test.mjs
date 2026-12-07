import fs from "node:fs";
import assert from "node:assert/strict";

const script = fs.readFileSync(process.argv[2] || new URL("static/jobform.js", import.meta.url), "utf8");

class El {
  constructor(name, attrs = {}) {
    this.name = name;
    this.attrs = attrs;
    this.dataset = {};
    this.children = [];
    this.parent = null;
    this.focused = false;
  }
  append(...kids) {
    for (const k of kids) {
      k.parent = this;
      this.children.push(k);
    }
  }
  remove() {
    this.parent.children = this.parent.children.filter((c) => c !== this);
    this.parent = null;
  }
  closest(sel) {
    const attr = sel.slice(1, -1);
    for (let el = this; el; el = el.parent) if (attr in el.attrs) return el;
    return null;
  }
  querySelector(sel) {
    const skipHidden = sel.includes(":not([type=hidden])");
    return this.children.find((c) => c.name === "input" && !(skipHidden && c.attrs.type === "hidden")) ?? null;
  }
  focus() { this.focused = true; }
  cloneNode() {
    const copy = new El(this.name, { ...this.attrs });
    copy.append(...this.children.map((c) => c.cloneNode()));
    return copy;
  }
}

function page(fields = [new El("input")]) {
  const rows = new El("tbody");
  const blank = new El("tr", { "data-row": "" });
  blank.append(...fields);
  const template = new El("template");
  template.dataset.rows = "env-rows";
  template.content = { firstElementChild: blank };
  const add = new El("button", { "data-add-row": "env-row" });
  add.dataset.addRow = "env-row";
  const byID = { "env-rows": rows, "env-row": template };
  let click;
  globalThis.document = {
    addEventListener: (type, fn) => { if (type === "click") click = fn; },
    getElementById: (id) => byID[id] ?? null,
  };
  new Function(script)();
  return { rows, add, blank, click: (target) => click({ target }) };
}

{
  const { rows, add, blank, click } = page();
  click(add);
  click(add);
  assert.equal(rows.children.length, 2, "each click adds a row");
  assert.notEqual(rows.children[0], blank, "a row is a copy of the template's");
  assert.equal(rows.children[1].children[0].focused, true, "the new row's first field takes the focus");
  const remove = new El("button", { "data-remove-row": "" });
  rows.children[0].append(remove);
  click(remove);
  assert.equal(rows.children.length, 1, "Remove takes its row away");
  click(new El("span"));
  assert.equal(rows.children.length, 1, "a click elsewhere changes nothing");
}

{
  const { rows, add, click } = page([new El("input", { type: "hidden" }), new El("input", { name: "stage.name" })]);
  click(add);
  const [was, name] = rows.children[0].children;
  assert.equal(was.focused, false, "a stage's hidden field never takes the focus");
  assert.equal(name.focused, true, "a new stage's name takes the focus");
}

console.log("jobform.js: ok");
