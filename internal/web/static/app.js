"use strict";

for (const el of document.querySelectorAll("[data-timezone]")) {
  el.value = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
}

for (const form of document.querySelectorAll("[data-confirm]")) {
  form.addEventListener("submit", (e) => {
    if (!confirm(form.dataset.confirm)) e.preventDefault();
  });
}

for (const button of document.querySelectorAll("[data-copy]")) {
  button.addEventListener("click", async () => {
    const source = document.getElementById(button.dataset.copy);
    const label = button.textContent;
    try {
      await navigator.clipboard.writeText(source.value ?? source.textContent);
      button.textContent = "Copied";
    } catch {
      if (source.select) source.select();
      else getSelection().selectAllChildren(source);
      button.textContent = "Selected. Press copy on your keyboard";
    }
    setTimeout(() => { button.textContent = label; }, 2500);
  });
}

const moduleForm = document.querySelector("[data-module-form]");
if (moduleForm) {
  const showModule = () => {
    const chosen = moduleForm.querySelector("[name=module]:checked")?.value;
    for (const part of moduleForm.querySelectorAll("[data-for]")) {
      part.hidden = !part.dataset.for.split(" ").includes(chosen);
    }
  };
  moduleForm.addEventListener("change", showModule);
  showModule();
  const rows = moduleForm.querySelector("[data-rows]");
  moduleForm.querySelector("[data-add-row]").addEventListener("click", () => {
    const row = rows.lastElementChild.cloneNode(true);
    row.querySelector("select").value = rows.lastElementChild.querySelector("select").value;
    const number = row.querySelector("input");
    number.value = "";
    rows.append(row);
    number.focus();
  });
}

for (const area of document.querySelectorAll("[data-count]")) {
  const out = document.getElementById(area.dataset.count);
  const update = () => {
    const words = area.value.split(/[\s—–]+/).filter(Boolean).length;
    const task = area.form.querySelector("[name=task]:checked")?.value;
    out.textContent = `${words} words, minimum ${task === "1" ? 150 : 250}`;
  };
  area.form.addEventListener("input", update);
  update();
}

for (const chart of document.querySelectorAll(".scores article")) {
  const tip = chart.querySelector(".tip");
  if (!tip) continue;
  const rest = tip.textContent;
  for (const mark of chart.querySelectorAll("[data-tip]")) {
    const show = () => { tip.textContent = mark.dataset.tip; };
    const hide = () => { tip.textContent = rest; };
    mark.addEventListener("pointerenter", show);
    mark.addEventListener("pointerleave", hide);
    mark.addEventListener("focus", show);
    mark.addEventListener("blur", hide);
  }
}

const menus = document.querySelectorAll(".menu");
document.addEventListener("click", (e) => {
  for (const menu of menus) if (!menu.contains(e.target)) menu.open = false;
});
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape") for (const menu of menus) menu.open = false;
});

const review = document.querySelector("[data-review]");
if (review) {
  review.classList.add("has-keys");
  const answer = review.querySelector(".answer");
  document.addEventListener("keydown", (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey || e.repeat || e.target.closest("button, a, input, summary")) return;
    if (!answer.open && (e.key === " " || e.key === "Enter")) {
      e.preventDefault();
      answer.open = true;
    } else if (answer.open && (e.key === "1" || e.key === "2")) {
      review.querySelector(`[value=${e.key === "1" ? "again" : "good"}]`).click();
    }
  });
}

document.getElementById("output")?.scrollIntoView();
