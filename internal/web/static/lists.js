(() => {
  for (const field of document.querySelectorAll("textarea[data-list]")) {
    const item = field.dataset.list;
    const tags = document.createElement("ul");
    tags.className = "scope-tags";
    const row = document.createElement("div");
    row.className = "list-add";
    const entry = document.createElement("input");
    entry.className = "entry";
    entry.setAttribute("aria-label", "Add " + item);
    entry.setAttribute("autocomplete", "off");
    entry.setAttribute("autocapitalize", "none");
    entry.spellcheck = false;
    const add = document.createElement("button");
    add.type = "button";
    add.className = "action action-small";
    add.textContent = "Add";
    row.append(entry, add);
    field.hidden = true;
    field.after(tags, row);

    const values = () => field.value.split("\n").map((v) => v.trim()).filter((v) => v !== "");
    const keep = (list) => { field.value = list.join("\n"); };

    const render = () => {
      tags.replaceChildren();
      for (const value of values()) {
        const tag = document.createElement("li");
        tag.className = "tag scope-tag";
        const name = document.createElement("span");
        name.textContent = value;
        const remove = document.createElement("button");
        remove.type = "button";
        remove.textContent = "x";
        remove.setAttribute("aria-label", "Remove " + value);
        remove.addEventListener("click", (event) => {
          event.stopPropagation();
          keep(values().filter((v) => v !== value));
          render();
          entry.focus();
        });
        tag.append(name, remove);
        tags.append(tag);
      }
    };

    const take = () => {
      const value = entry.value.trim();
      if (value !== "" && !values().includes(value)) keep([...values(), value]);
      entry.value = "";
      render();
      entry.focus();
    };
    add.addEventListener("click", take);
    entry.addEventListener("keydown", (event) => {
      if (event.key !== "Enter") return;
      event.preventDefault();
      take();
    });
    render();
  }
})();
