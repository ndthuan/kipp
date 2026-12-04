(() => {
  const split = (text) => text.split(",").map((t) => t.trim()).filter((t) => t !== "");

  for (const field of document.querySelectorAll("input[data-tags]")) {
    const tags = document.createElement("ul");
    tags.className = "scope-tags";
    const entry = document.createElement("input");
    entry.className = "entry";
    entry.setAttribute("autocomplete", "off");
    entry.setAttribute("autocapitalize", "none");
    entry.setAttribute("spellcheck", "false");
    for (const name of ["list", "aria-describedby", "pattern", "title"]) {
      const value = field.getAttribute(name);
      if (value !== null) {
        entry.setAttribute(name, value);
        field.removeAttribute(name);
      }
    }
    entry.id = field.id;
    field.id = "";
    const required = field.required;
    field.required = false;
    field.type = "hidden";
    field.after(tags, entry);

    let values = split(field.value);

    const render = () => {
      field.value = values.join(",");
      entry.required = required && values.length === 0;
      tags.replaceChildren();
      for (const value of values) {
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
          values = values.filter((v) => v !== value);
          render();
          entry.focus();
        });
        tag.append(name, remove);
        tags.append(tag);
      }
    };

    const commit = () => {
      for (const value of split(entry.value)) {
        if (!values.includes(value)) values.push(value);
      }
      entry.value = "";
      render();
    };

    entry.addEventListener("keydown", (event) => {
      if ((event.key === "Enter" || event.key === ",") && entry.value.trim() !== "") {
        event.preventDefault();
        commit();
      } else if (event.key === ",") {
        event.preventDefault();
      } else if (event.key === "Backspace" && entry.value === "" && values.length > 0) {
        values = values.slice(0, -1);
        render();
      }
    });
    entry.addEventListener("change", commit);
    field.form?.addEventListener("submit", commit);
    render();
  }
})();
