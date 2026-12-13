// Theme toggle: dark by default, the choice is remembered per browser.
(() => {
	const root = document.documentElement;
	const button = document.getElementById("q2a-theme-toggle");
	if (!button) return;
	const showIcon = () => {
		// show what clicking will switch to
		button.querySelector("i").className = root.dataset.bsTheme === "dark" ? "bi bi-sun" : "bi bi-moon-stars";
	};
	showIcon();
	button.addEventListener("click", () => {
		root.dataset.bsTheme = root.dataset.bsTheme === "dark" ? "light" : "dark";
		try { localStorage.setItem("q2a-theme", root.dataset.bsTheme); } catch (e) {}
		showIcon();
		document.dispatchEvent(new Event("q2a-theme")); // charts redraw in the new colors
	});
})();

// Tabs marked data-q2a-remember open the tab named in the URL hash and keep
// the hash updated, so reloads and redirects land on the same tab.
document.querySelectorAll("[data-q2a-remember]").forEach((tabs) => {
	const fromHash = tabs.querySelector(`[data-bs-target="${CSS.escape(location.hash)}"]`);
	if (location.hash && fromHash) bootstrap.Tab.getOrCreateInstance(fromHash).show();
	tabs.addEventListener("shown.bs.tab", (e) => {
		history.replaceState(null, "", e.target.dataset.bsTarget);
	});
});

// Forms marked data-q2a-confirm ask before submitting.
document.querySelectorAll("form[data-q2a-confirm]").forEach((form) => {
	form.addEventListener("submit", (e) => {
		if (!confirm(form.dataset.q2aConfirm)) e.preventDefault();
	});
});

// Buttons marked data-q2a-copy="#id" copy that field's text.
document.querySelectorAll("[data-q2a-copy]").forEach((button) => {
	button.addEventListener("click", async () => {
		const field = document.querySelector(button.dataset.q2aCopy);
		try {
			await navigator.clipboard.writeText(field.value);
		} catch (e) { // clipboard API needs https; fall back to selecting it
			field.select();
			document.execCommand("copy");
		}
		button.innerHTML = '<i class="bi bi-check2 me-1"></i>Copied';
	});
});

// Tables marked data-q2a-sortable sort by the column whose header is clicked,
// for headers marked data-q2a-sort="text", "number" or "newest" (a Unix time,
// most recent first). The first click sorts A to Z, lowest or newest first,
// and the next reverses it. A cell's data-q2a-value, if set, is what it sorts
// by; empty values go last either way. Ties go by the header marked
// data-q2a-sort-tiebreak, never reversed. The table starts sorted by the
// header marked data-q2a-sort-start (="reversed" to start the other way), or
// else by the tiebreak.
document.querySelectorAll("table[data-q2a-sortable]").forEach((table) => {
	const headers = [...table.tHead.rows[0].cells];
	const tiebreak = headers.findIndex((th) => th.hasAttribute("data-q2a-sort-tiebreak"));
	const start = headers.find((th) => th.hasAttribute("data-q2a-sort-start"));
	const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });
	const value = (row, col) => {
		const cell = row.cells[col];
		return (cell.dataset.q2aValue ?? cell.textContent).trim();
	};
	const compare = (row1, row2, col, dir) => {
		const a = value(row1, col), b = value(row2, col);
		if (!a || !b) return !a - !b;
		switch (headers[col].dataset.q2aSort) {
		case "number": return dir * (Number(a) - Number(b));
		case "newest": return dir * (Number(b) - Number(a));
		}
		return dir * collator.compare(a, b);
	};
	let sorted = { col: -1, dir: 1 };
	const sort = (col, dir) => {
		const body = table.tBodies[0];
		const rows = [...body.rows].sort((a, b) => compare(a, b, col, dir) || compare(a, b, tiebreak, 1));
		body.append(...rows);
		sorted = { col, dir };
		headers.forEach((th, i) => {
			if (!th.dataset.q2aSort) return;
			if (i !== col) {
				th.removeAttribute("aria-sort");
				th.querySelector("i").className = "bi bi-chevron-expand opacity-50";
				return;
			}
			// newest first is the values descending
			const ascending = (dir > 0) !== (th.dataset.q2aSort === "newest");
			th.setAttribute("aria-sort", ascending ? "ascending" : "descending");
			th.querySelector("i").className = ascending ? "bi bi-caret-up-fill" : "bi bi-caret-down-fill";
		});
	};
	headers.forEach((th, col) => {
		if (!th.dataset.q2aSort) return;
		const button = document.createElement("button");
		button.type = "button";
		button.className = "q2a-sort";
		button.append(...th.childNodes, document.createElement("i"));
		th.append(button);
		button.addEventListener("click", () => {
			sort(col, sorted.col === col ? -sorted.dir : 1);
		});
	});
	if (start) sort(headers.indexOf(start), start.dataset.q2aSortStart === "reversed" ? -1 : 1);
	else sort(tiebreak, 1);
});
