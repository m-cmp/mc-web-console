// Spec 추천 팝업의 위치(Priority location) 선택 공용 컴포넌트
//
// 등록 리전 select(GetConnConfigList 의 regionDetail.location, Provider 별 그룹) + Map 토글 →
// 접이식 지도(jsvectormap world_merc). 마커 클릭 = 그 리전 선택, 빈 곳 클릭 = 그 좌표 선택.
// 선택 결과는 숨은 위도·경도 input 에 넣고, 각 팝업은 그 값으로 RecommendSpec priority
// (location / coordinateClose)를 만든다. 기본값은 서울.
//
// 사용:
//   webconsolejs["common/component/regionMapPicker"].createRegionMapPicker({
//     container: "#spec-region-picker",       // select + Map 버튼이 들어갈 자리
//     panel: "#spec-region-picker-panel",     // 선택 위치 문구 + 접이식 지도가 들어갈 자리
//     selectId: "assistRecommendSpecConnectionName",
//     latInput: "#latitude", lonInput: "#longitude",
//     modal: "#spec-search",                  // 열릴 때 숨은 값 재기록·지도 크기 맞춤
//   })
// 같은 container 로 다시 부르면 기존 인스턴스를 돌려준다.
import jsVectorMap from "jsvectormap";
import "jsvectormap/dist/maps/world-merc.js";

const MAP_NAME = "world_merc";
const EARTH_RADIUS_KM = 6371;
// jsvectormap 투영 반지름(src/js/projection.js Proj.radius). 화면 좌표 → 위경도 역변환에 쓴다.
const PROJ_RADIUS = 6381372;
const CUSTOM_VALUE = "__custom_point";
const SEOUL_FALLBACK = { lat: 37.5326, lon: 127.024612, label: "Seoul" };

const PROVIDER_COLORS = {
	aws: "#ff9900",
	azure: "#0078d4",
	gcp: "#34a853",
	alibaba: "#e4393c",
	tencent: "#00a3e0",
	ibm: "#8a3ffc",
	ncp: "#7cb305",
	nhn: "#5c6bc0",
	kt: "#d63384",
	openstack: "#ad5e00",
};

function providerColor(provider) {
	return PROVIDER_COLORS[String(provider || "").toLowerCase()] || "#6c757d";
}

function providerLabel(provider) {
	return String(provider || "").toUpperCase();
}

function el(target) {
	if (!target) return null;
	if (typeof target === "string") return document.querySelector(target);
	return target;
}

function round2(v) {
	return Math.round(v * 100) / 100;
}

function formatCoords(lat, lon) {
	return "(" + round2(lat).toFixed(2) + ", " + round2(lon).toFixed(2) + ")";
}

function distanceKm(lat1, lon1, lat2, lon2) {
	const toRad = Math.PI / 180;
	const dLat = (lat2 - lat1) * toRad;
	const dLon = (lon2 - lon1) * toRad;
	const a = Math.sin(dLat / 2) ** 2
		+ Math.cos(lat1 * toRad) * Math.cos(lat2 * toRad) * Math.sin(dLon / 2) ** 2;
	return 2 * EARTH_RADIUS_KM * Math.asin(Math.min(1, Math.sqrt(a)));
}

function escapeHtml(s) {
	return String(s == null ? "" : s)
		.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
		.replace(/"/g, "&quot;").replace(/'/g, "&#39;");
}

// GetConnConfigList → 좌표가 있는 리전 목록(Provider+리전 단위로 중복 제거)
export function regionsFromConnections(connections) {
	const byKey = new Map();
	(connections || []).forEach((c) => {
		const rd = c && c.regionDetail;
		const loc = rd && rd.location;
		const lat = loc ? Number(loc.latitude) : NaN;
		const lon = loc ? Number(loc.longitude) : NaN;
		if (!Number.isFinite(lat) || !Number.isFinite(lon) || (lat === 0 && lon === 0)) return;
		const provider = String(c.providerName || "").toLowerCase();
		const region = rd.regionId || rd.regionName || c.regionZoneInfoName || c.configName;
		if (!provider || !region) return;
		const key = provider + "/" + region;
		if (byKey.has(key)) return;
		byKey.set(key, {
			key,
			provider,
			region,
			display: loc.display || "",
			lat,
			lon,
		});
	});
	return [...byKey.values()].sort((a, b) =>
		a.provider === b.provider ? a.region.localeCompare(b.region) : a.provider.localeCompare(b.provider));
}

export function nearestRegion(regions, lat, lon) {
	let best = null;
	(regions || []).forEach((r) => {
		const d = distanceKm(lat, lon, r.lat, r.lon);
		if (!best || d < best.distanceKm) best = { region: r, distanceKm: d };
	});
	return best;
}

// 기본 리전: AWS ap-northeast-2 → 이름에 Seoul 이 들어간 첫 리전 → 없으면 null(서울 좌표 사용)
function defaultSeoulRegion(regions) {
	return regions.find((r) => r.provider === "aws" && r.region === "ap-northeast-2")
		|| regions.find((r) => /seoul/i.test(r.display))
		|| null;
}

async function loadConnections() {
	// 팝업 위에 페이지 로더를 띄우지 않도록 loaderType none 으로 부른다
	const apis = ["common/api/services/infra_api", "common/api/services/k8s_api"];
	for (const name of apis) {
		const api = window.webconsolejs && window.webconsolejs[name];
		if (api && typeof api.getCloudConnection === "function") {
			return api.getCloudConnection({ loaderType: "none" });
		}
	}
	throw new Error("getCloudConnection is not available on this page");
}

// 컨테이너 좌표(px) → 위경도. jsvectormap coordsToPoint 의 역변환(merc 투영).
function pointToCoords(map, x, y) {
	const data = map._mapData;
	const proj = data && data.projection;
	if (!proj || proj.type !== "merc") return null;
	const inset = data.insets[0];
	const ix = (x - map.transX * map.scale - inset.left * map.scale) / map.scale;
	const iy = (y - map.transY * map.scale - inset.top * map.scale) / map.scale;
	const [b0, b1] = inset.bbox;
	const X = ix / inset.width * (b1.x - b0.x) + b0.x;
	const Y = iy / inset.height * (b1.y - b0.y) + b0.y;
	let lon = X / PROJ_RADIUS * 180 / Math.PI + (proj.centralMeridian || 0);
	let lat = (2 * Math.atan(Math.exp(-Y / PROJ_RADIUS)) - Math.PI / 2) * 180 / Math.PI;
	lon = ((lon + 540) % 360) - 180;
	lat = Math.max(-85, Math.min(85, lat));
	return { lat, lon };
}

class RegionMapPicker {
	constructor(opts) {
		this.opts = opts;
		this.container = el(opts.container);
		this.panel = el(opts.panel) || this.container;
		this.selectId = opts.selectId;
		this.regions = [];
		this.state = null; // { type: 'region'|'point', lat, lon, key?, label? }
		this.map = null;
		this.markerKeys = [];
		this.pinConfig = null;
		this.userChose = false;
		this.loaded = false;
		this._render();
		this._bind();
		// 목록을 받기 전에도 바로 조회할 수 있게 서울 좌표를 먼저 넣는다
		this._applyDefault();
		this.ready = null;
		// 등록 리전은 팝업을 처음 열 때(모달이 없으면 바로) 불러온다
		if (!el(opts.modal)) this.load();
	}

	load() {
		if (!this.ready) this.ready = this._load();
		return this.ready;
	}

	_render() {
		const id = this.selectId;
		this.container.innerHTML =
			'<div class="input-group region-map-picker">'
			+ '<select class="form-select" id="' + id + '" name="' + id + '" aria-label="Location">'
			+ '<option value="" disabled>Loading regions...</option>'
			+ "</select>"
			+ '<button type="button" class="btn btn-outline-secondary" id="' + id + '-map-toggle" aria-expanded="false" aria-controls="' + id + '-map-panel">'
			+ '<i class="ti ti-map-2 me-1"></i>Map</button>'
			+ "</div>";
		this.panel.innerHTML =
			'<div class="small text-secondary region-map-picker-selected" id="' + id + '-selected"></div>'
			+ '<div class="region-map-picker-panel mt-2" id="' + id + '-map-panel" style="display:none">'
			+ '<div class="region-map-picker-map border rounded" id="' + id + '-map" style="height:400px"></div>'
			+ '<div class="d-flex flex-wrap gap-2 align-items-center small text-secondary mt-1" id="' + id + '-legend"></div>'
			+ '<div class="small text-secondary">Click a marker to select that region, or click anywhere else on the map to use that point.</div>'
			+ "</div>";
		this.select = this.container.querySelector("select");
		this.toggleBtn = this.container.querySelector("#" + CSS.escape(id) + "-map-toggle");
		this.textEl = this.panel.querySelector("#" + CSS.escape(id) + "-selected");
		this.mapPanel = this.panel.querySelector("#" + CSS.escape(id) + "-map-panel");
		this.mapEl = this.panel.querySelector("#" + CSS.escape(id) + "-map");
		this.legendEl = this.panel.querySelector("#" + CSS.escape(id) + "-legend");
	}

	_bind() {
		this.select.addEventListener("change", () => {
			const v = this.select.value;
			if (v === CUSTOM_VALUE || v === "") return;
			this.userChose = true;
			this.selectRegion(v);
		});
		this.toggleBtn.addEventListener("click", () => this.toggleMap());
		const modal = el(this.opts.modal);
		if (modal) {
			modal.addEventListener("show.bs.modal", () => this.load());
			modal.addEventListener("shown.bs.modal", () => {
				// 폼 초기화(select 값 비움)면 기본값으로, 아니면 현재 선택을 숨은 값에 다시 쓴다
				// (다른 화면 코드가 같은 #latitude/#longitude 를 비우는 경우가 있다)
				if (!this.select.value) {
					this.userChose = false;
					this._applyDefault();
				} else {
					this._writeInputs();
				}
				if (this.isMapOpen() && this.map) {
					this.map.updateSize();
					this._updatePin();
				}
			});
		}
	}

	async _load() {
		try {
			const conns = await loadConnections();
			this.regions = regionsFromConnections(conns);
		} catch (e) {
			console.error("regionMapPicker: failed to load connections", e);
			this.regions = [];
			this.ready = null; // 다음에 팝업을 열 때 다시 시도(지도는 목록을 받은 뒤에만 만든다)
			this._fillSelect();
			this._syncSelect();
			return;
		}
		this.loaded = true;
		this._fillSelect();
		this._renderLegend();
		if (!this.userChose) {
			this._applyDefault();
		} else {
			this._syncSelect();
		}
		if (this.isMapOpen()) this._ensureMap();
	}

	_fillSelect() {
		const groups = new Map();
		this.regions.forEach((r) => {
			if (!groups.has(r.provider)) groups.set(r.provider, []);
			groups.get(r.provider).push(r);
		});
		let html = '<option value="' + CUSTOM_VALUE + '" hidden>Custom point</option>';
		if (this.regions.length === 0) {
			html += '<option value="" disabled>No registered regions</option>';
		}
		groups.forEach((list, provider) => {
			html += '<optgroup label="' + escapeHtml(providerLabel(provider)) + '">';
			list.forEach((r) => {
				html += '<option value="' + escapeHtml(r.key) + '">'
					+ escapeHtml(r.region + (r.display ? " · " + r.display : "")) + "</option>";
			});
			html += "</optgroup>";
		});
		this.select.innerHTML = html;
	}

	_renderLegend() {
		const providers = [...new Set(this.regions.map((r) => r.provider))];
		this.legendEl.innerHTML = providers.map((p) =>
			'<span class="d-inline-flex align-items-center gap-1">'
			+ '<span class="d-inline-block rounded-circle" style="width:8px;height:8px;background:' + providerColor(p) + '"></span>'
			+ escapeHtml(providerLabel(p)) + "</span>").join("");
	}

	_applyDefault() {
		const r = defaultSeoulRegion(this.regions);
		if (r) {
			this.selectRegion(r.key, { silent: true });
		} else {
			this.selectPoint(SEOUL_FALLBACK.lat, SEOUL_FALLBACK.lon, { silent: true, label: SEOUL_FALLBACK.label });
		}
	}

	isMapOpen() {
		return this.mapPanel.style.display !== "none";
	}

	toggleMap(open) {
		const next = open === undefined ? !this.isMapOpen() : !!open;
		this.mapPanel.style.display = next ? "" : "none";
		this.toggleBtn.setAttribute("aria-expanded", String(next));
		this.toggleBtn.classList.toggle("active", next);
		if (next) {
			this.load();
			this._ensureMap();
		}
	}

	_ensureMap() {
		// 지도는 펼친 뒤(크기가 정해진 뒤)에 만든다. 이미 있으면 크기만 다시 맞춘다.
		if (this.map) {
			this.map.updateSize();
			this._updatePin();
			return;
		}
		// 등록 리전을 받은 뒤, 펼쳐져 크기가 있을 때만 만든다(_load 끝에서 다시 부른다)
		if (!this.loaded || !this.mapEl.offsetWidth) return;
		const self = this;
		this.markerKeys = this.regions.map((r) => r.key);
		this.map = new jsVectorMap({
			selector: this.mapEl,
			map: MAP_NAME,
			zoomButtons: true,
			zoomOnScroll: false,
			draggable: true,
			showTooltip: true,
			regionStyle: {
				initial: { fill: "#d5dae1" },
				hover: { fillOpacity: 1, cursor: "crosshair" },
			},
			markerStyle: {
				initial: { r: 3, stroke: "#ffffff", strokeWidth: 1, strokeOpacity: 1, fillOpacity: 0.9 },
				hover: { cursor: "pointer", fillOpacity: 1 },
			},
			markers: this.regions.map((r) => ({
				name: providerLabel(r.provider) + " " + r.region + (r.display ? " · " + r.display : ""),
				coords: [r.lat, r.lon],
				style: { initial: { fill: providerColor(r.provider) } },
			})),
			onMarkerClick(event, index) {
				const key = self.markerKeys[Number(index)];
				if (!key) return; // 선택 위치 핀
				self.userChose = true;
				self.selectRegion(key);
			},
		});
		this._bindMapClick();
		this._updatePin();
	}

	_bindMapClick() {
		let down = null;
		this.mapEl.addEventListener("mousedown", (e) => { down = { x: e.clientX, y: e.clientY }; });
		this.mapEl.addEventListener("click", (e) => {
			const moved = down ? Math.abs(e.clientX - down.x) + Math.abs(e.clientY - down.y) : 0;
			down = null;
			if (moved > 5) return; // 끌어서 이동한 경우
			if (e.target.closest(".jvm-marker, .jvm-zoom-btn")) return;
			const rect = this.mapEl.getBoundingClientRect();
			const c = pointToCoords(this.map, e.clientX - rect.left, e.clientY - rect.top);
			if (!c) return;
			this.userChose = true;
			this.selectPoint(c.lat, c.lon);
		});
	}

	selectRegion(key, { silent } = {}) {
		const r = this.regions.find((x) => x.key === key);
		if (!r) return;
		if (!silent) this.userChose = true;
		this.state = { type: "region", key: r.key, lat: r.lat, lon: r.lon };
		this._commit("Selected: " + providerLabel(r.provider) + " " + r.region
			+ (r.display ? " · " + r.display : "") + " " + formatCoords(r.lat, r.lon));
	}

	selectPoint(lat, lon, { silent, label } = {}) {
		lat = Number(lat); lon = Number(lon);
		if (!Number.isFinite(lat) || !Number.isFinite(lon)) return;
		if (!silent) this.userChose = true;
		this.state = { type: "point", lat, lon, label };
		const near = nearestRegion(this.regions, lat, lon);
		let text = (label ? label + " " : "Point ") + formatCoords(lat, lon);
		if (near) {
			text += " · Nearest region: " + providerLabel(near.region.provider) + " " + near.region.region
				+ (near.region.display ? " · " + near.region.display : "")
				+ " (" + Math.round(near.distanceKm).toLocaleString("en-US") + " km)";
		}
		this._commit(text);
	}

	_commit(text) {
		this._writeInputs();
		this._syncSelect();
		this.textEl.textContent = text;
		this.textEl.dataset.lat = String(this.state.lat);
		this.textEl.dataset.lon = String(this.state.lon);
		this._updatePin();
	}

	_writeInputs() {
		if (!this.state) return;
		const latEl = el(this.opts.latInput);
		const lonEl = el(this.opts.lonInput);
		if (latEl) latEl.value = String(this.state.lat);
		if (lonEl) lonEl.value = String(this.state.lon);
	}

	_syncSelect() {
		if (!this.state) return;
		if (this.state.type === "region") {
			this.select.value = this.state.key;
			return;
		}
		const opt = this.select.querySelector('option[value="' + CUSTOM_VALUE + '"]');
		if (opt) {
			opt.hidden = false;
			opt.textContent = (this.state.label ? this.state.label + " " : "Custom point ") + formatCoords(this.state.lat, this.state.lon);
			this.select.value = CUSTOM_VALUE;
		}
	}

	_updatePin() {
		if (!this.map || !this.state) return;
		// 이전 핀을 지운다. jsvectormap 1.7 의 _markers[키] 는 { _uid, config, element } 라 config 로 찾는다
		// (getConfig 는 없다). 리전 마커는 0..N-1 키로 처음에 만들어지고 핀은 항상 마지막 키(N)라,
		// 핀을 지우고 다시 넣어도 새 키가 리전 마커 키와 겹치지 않는다.
		const markers = this.map._markers || {};
		Object.keys(markers)
			.filter((k) => markers[k] && markers[k].config && markers[k].config.isSelectedPin)
			.forEach((k) => this.map.removeMarkers([k]));
		// 리전 마커와 같은 좌표면 jsvectormap 이 중복으로 보고 건너뛰므로 아주 조금 비켜 둔다
		this.pinConfig = {
			name: "Selected location",
			isSelectedPin: true,
			coords: [this.state.lat + 0.0001, this.state.lon + 0.0001],
			style: { initial: { fill: "#d63939", r: 7, stroke: "#ffffff", strokeWidth: 3, strokeOpacity: 1 } },
		};
		this.map.addMarkers(this.pinConfig);
	}

	getSelection() {
		return this.state ? { ...this.state } : null;
	}

	reset() {
		this.userChose = false;
		this._applyDefault();
	}
}

export function createRegionMapPicker(opts) {
	const container = el(opts && opts.container);
	if (!container) {
		console.error("regionMapPicker: container not found", opts && opts.container);
		return null;
	}
	if (container.__regionMapPicker) return container.__regionMapPicker;
	const picker = new RegionMapPicker(opts);
	container.__regionMapPicker = picker;
	return picker;
}
