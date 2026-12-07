(() => {
  document.addEventListener("click", (event) => {
    const add = event.target.closest("[data-add-row]");
    if (add) {
      const template = document.getElementById(add.dataset.addRow);
      const row = template.content.firstElementChild.cloneNode(true);
      document.getElementById(template.dataset.rows).append(row);
      row.querySelector("input:not([type=hidden]), select, textarea")?.focus();
      return;
    }
    const remove = event.target.closest("[data-remove-row]");
    if (remove) remove.closest("[data-row]").remove();
  });
})();
