// The page shows what the program measures, and tells it what the user wants.

/** The outline of a stick is drawn in steps of 5 degrees, like the program measures it. */
const SECTORS = 72;

const $ = (selector, root = document) => root.querySelector(selector);
const percent = (value) => `${Math.round(value * 100)} %`;

/** Returns a point on a circle around the center. The angle is given in sectors. */
function point(sector, radius) {
	const angle = (sector / SECTORS) * 2 * Math.PI;
	return `${(Math.cos(angle) * radius).toFixed(3)} ${(Math.sin(angle) * radius).toFixed(3)}`;
}

/** One line in the picture of a stick: either what the controller says or the corrected version. */
class Trace {
	constructor(root, kind) {
		this.dot = $(`.dot.${kind}`, root);
		this.outline = $(`.outline.${kind}`, root);
		[this.tilt, this.weakest] = root.querySelectorAll(`tbody .${kind}`);
		this.clear();
	}

	clear() {
		this.reach = new Array(SECTORS).fill(0); // how far the stick got in every direction
	}

	update({ x, y }) {
		const distance = Math.hypot(x, y);
		const turns = Math.atan2(y, x) / (2 * Math.PI);
		const sector = (Math.round(turns * SECTORS) + SECTORS) % SECTORS;
		this.reach[sector] = Math.max(this.reach[sector], distance);

		// Directions that the stick hasn't seen yet leave a gap in the line. Near the center,
		// there is no real direction.
		const seen = this.reach.map((distance) => distance > 0.5);
		const complete = seen.every(Boolean);
		const line = this.reach.map((distance, i) =>
			seen[i] ? (seen[i - 1] ? "L" : "M") + point(i, distance) : "");

		this.dot.setAttribute("cx", x);
		this.dot.setAttribute("cy", y);
		this.outline.setAttribute("d", line.join("") + (complete ? "Z" : ""));
		this.tilt.textContent = percent(distance);
		this.weakest.textContent = complete ? percent(Math.min(...this.reach)) : "–";
	}
}

/** One stick with its trigger, its picture and its numbers. */
class Stick {
	constructor(side) {
		const name = side === "left" ? "Left" : "Right";
		const root = $(`#${side}`);
		root.append($("#stick").content.cloneNode(true));
		$("h2", root).textContent = `${name} stick`;
		$(".trigger span", root).textContent = `${name} trigger`;
		$("svg", root).setAttribute("aria-label", `Position of the ${side} stick`);
		$("button", root).addEventListener("click", () => this.clear());

		this.side = side;
		this.bar = $(".bar div", root);
		this.original = new Trace(root, "original");
		this.corrected = new Trace(root, "corrected");
		this.ring = $(".ring", root);
		for (let i = 0; i < SECTORS; i++) {
			const arc = document.createElementNS("http://www.w3.org/2000/svg", "path");
			arc.setAttribute("d", `M${point(i - 0.4, 1.1)}A1.1 1.1 0 0 1 ${point(i + 0.4, 1.1)}`);
			this.ring.append(arc);
		}
	}

	clear() {
		this.original.clear();
		this.corrected.clear();
	}

	update({ raw, corrected, calibration }) {
		this.bar.style.transform = `scaleX(${raw[`${this.side}Trigger`]})`;
		this.original.update(raw[this.side]);
		this.corrected.update(corrected[this.side]);

		// While the calibration measures this stick, the ring shows which directions are missing.
		const rounds = calibration?.task.startsWith(this.side) ? calibration.ring : undefined;
		this.ring.style.display = rounds ? "" : "none";
		rounds?.forEach((n, i) => {
			this.ring.children[i].style.opacity = [0.12, 0.35, 0.65, 1][n];
		});
	}
}

const sticks = [new Stick("left"), new Stick("right")];

/** Sends a wish to the program. The next status shows whether it came true. */
function send(path, body) {
	return fetch(path, { method: "POST", body: body && JSON.stringify(body) });
}

for (const button of document.querySelectorAll("[data-send]")) {
	button.addEventListener("click", () => send(button.dataset.send));
}
$("#correct").addEventListener("change", (event) => {
	send(event.target.checked ? "correct/on" : "correct/off");
});

const sliders = ["deadzone", "edge", "diagonals"].map((id) => $(`#${id}`));
for (const slider of sliders) {
	slider.addEventListener("input", () => {
		showValue(slider);
		send("settings", Object.fromEntries(sliders.map((s) => [s.id, s.valueAsNumber])));
	});
}

function showValue(slider) {
	$("output", slider.parentElement).textContent = percent(slider.valueAsNumber);
}

/** Changes a text only if necessary, because screen readers repeat it every time. */
function setText(selector, text) {
	const element = $(selector);
	if (element.textContent !== text) {
		element.textContent = text;
	}
}

function showProblem(problem) {
	setText("#problem span", problem?.text ?? "");
	$("#problem a").href = problem?.link ?? "";
	$("#problem a").hidden = !problem?.link;
	$("#problem").hidden = !problem;
}

let calibrated; // the time of the calibration that the lines belong to

function show(status) {
	document.body.classList.toggle("calibrated", Boolean(status.calibrated));
	setText("#controller", status.controller || "No controller");
	showProblem(status.problem);

	if (status.calibrated !== calibrated) {
		calibrated = status.calibrated;
		sticks.forEach((stick) => stick.clear());
	}
	sticks.forEach((stick) => stick.update(status));

	const { calibration, settings } = status;
	$("#panel").dataset.view = calibration ? "calibrate"
		: settings ? "ready"
		: status.controller ? "start"
		: "wait";

	if (calibration) {
		setText("#step", `Step ${calibration.step} of ${calibration.steps}`);
		setText("#task", calibration.text);
		setText("#hint", calibration.hint);
		$("#done").value = calibration.done;
	} else if (settings) {
		$("#correct").checked = status.wanted;
		setText("#effect", status.active
			? "Games see the corrected sticks. Games that were already open may need a restart."
			: "Games still see the original sticks.");
		for (const slider of sliders) {
			if (slider !== document.activeElement) {
				slider.value = settings[slider.id];
				showValue(slider);
			}
		}
	}
}

const updates = new EventSource("status");
updates.addEventListener("message", (event) => show(JSON.parse(event.data)));
updates.addEventListener("error", () => {
	// The browser keeps trying, so the page wakes up when the program is started again.
	$("#panel").dataset.view = "wait";
	setText("#controller", "");
	showProblem({ text: "Hall Monitor is closed. Start it again to use this page." });
});
