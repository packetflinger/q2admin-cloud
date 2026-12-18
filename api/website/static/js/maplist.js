// Drag-and-drop reordering for a maplist's maps. Rows are dragged within
// the table; on drop the new order is posted, and the page reloads if the
// server refuses it so it never shows an order that wasn't saved. The arrow
// buttons do the same without dragging (touch screens, keyboards).
(() => {
	const body = document.querySelector("tbody[data-q2a-sortable]");
	if (!body) return;
	let dragging = null;
	let before = "";

	const order = () => [...body.querySelectorAll("tr[data-entry]")].map((tr) => tr.dataset.entry);

	// keep the numbers and the first/last arrows right after a move
	const refresh = () => {
		const rows = [...body.querySelectorAll("tr[data-entry]")];
		rows.forEach((tr, i) => {
			tr.querySelector("[data-q2a-position]").textContent = i + 1;
			tr.querySelector('button[value="up"]').disabled = i === 0;
			tr.querySelector('button[value="down"]').disabled = i === rows.length - 1;
		});
	};

	body.addEventListener("dragstart", (e) => {
		dragging = e.target.closest("tr[data-entry]");
		if (!dragging) return;
		before = order().join();
		dragging.classList.add("q2a-dragging");
		e.dataTransfer.effectAllowed = "move";
		e.dataTransfer.setData("text/plain", dragging.dataset.entry); // Firefox needs data to start a drag
	});

	body.addEventListener("dragover", (e) => {
		if (!dragging) return;
		e.preventDefault();
		const over = e.target.closest("tr[data-entry]");
		if (!over || over === dragging) return;
		const box = over.getBoundingClientRect();
		body.insertBefore(dragging, e.clientY < box.top + box.height / 2 ? over : over.nextSibling);
	});

	body.addEventListener("drop", (e) => e.preventDefault());

	body.addEventListener("dragend", async () => {
		if (!dragging) return;
		dragging.classList.remove("q2a-dragging");
		dragging = null;
		const ids = order();
		if (ids.join() === before) return;
		refresh();
		const form = new URLSearchParams();
		ids.forEach((id) => form.append("entry", id));
		try {
			const res = await fetch(body.dataset.q2aSortable, { method: "POST", body: form });
			if (!res.ok) throw new Error(await res.text());
		} catch (err) {
			alert("The new order wasn't saved: " + err.message);
			location.reload();
		}
	});
})();
