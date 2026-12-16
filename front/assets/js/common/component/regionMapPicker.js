// Spec 추천 팝업의 위치(Priority location) 선택 공용 컴포넌트
//
// 위치(도시) select + Map 토글 → 접이식 지도(jsvectormap world_merc).
// 위치 목록은 GetConnConfigList 의 regionDetail.location 을 도시 이름 기준(이름이 달라도 50km 이내면 합침)으로 묶어 도시 단위로 한 번씩만 보여 준다
// (같은 도시가 CSP 마다 반복되지 않게). select 는 대륙별 그룹, 지도 마커는 위치당 1개(크기 = CSP 수).
// 마커 클릭 = 그 위치 선택, 빈 곳 클릭 = 그 좌표 선택.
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

const LOCATION_MARKER_COLOR = "#206bc4";
const MAX_PROVIDER_LABELS = 6;

// 도시 이름이 다르게 적혀도(예 Pangyo·Pyeongchon·Seoul) 이 거리 안이면 같은 위치로 합친다
const LOCATION_MERGE_KM = 50;
// 같은 도시의 다른 표기
const CITY_ALIASES = {
	"n. virginia": "Virginia",
	"northern virginia": "Virginia",
};
const CONTINENT_ORDER = ["Asia Pacific", "North America", "Europe", "South America", "Middle East & Africa"];
const PROVIDER_LABELS = {
	aws: "AWS", azure: "Azure", gcp: "GCP", alibaba: "Alibaba", tencent: "Tencent",
	ibm: "IBM", ncp: "NCP", nhn: "NHN", kt: "KT", openstack: "OpenStack",
};
// display 문자열의 지역·국가 표기 → 국가 이름(국가가 아닌 넓은 지역 표기는 null)
const AREA_TO_COUNTRY = {
	"usa": "USA", "us": "USA", "us east": "USA", "western us": "USA", "united states": "USA",
	"uk": "UK", "united kingdom": "UK",
	"china": "China", "north china": "China", "east china": "China", "south china": "China", "southwest china": "China",
	"southeast asia": null, "asia pacific": null, "europe": null, "africa": null, "apac": null,
	"north america": null, "south america": null, "middle east": null,
};
const COUNTRIES = ["South Korea", "Japan", "Singapore", "Malaysia", "Indonesia", "Philippines", "Thailand", "India",
	"Australia", "Taiwan", "Hong Kong", "China", "USA", "Canada", "Mexico", "Brazil", "Chile", "UK", "Ireland",
	"Germany", "France", "Italy", "Spain", "Netherlands", "Belgium", "Switzerland", "Sweden", "Finland", "Poland",
	"Israel", "Qatar", "Saudi Arabia", "UAE", "South Africa"];

function countryOf(word) {
	const w = String(word || "").trim();
	const k = w.toLowerCase();
	if (Object.prototype.hasOwnProperty.call(AREA_TO_COUNTRY, k)) return { known: true, country: AREA_TO_COUNTRY[k] };
	const c = COUNTRIES.find((x) => x.toLowerCase() === k);
	return c ? { known: true, country: c } : { known: false, country: null };
}

// 도시 이름 정리: "Seoul(Gasan) / Pyeongchon" → "Seoul", "N. Virginia" → "Virginia"
function cleanCity(city) {
	let c = String(city || "").split("/")[0].replace(/\([^)]*\)/g, "").replace(/\s+/g, " ").trim();
	const alias = CITY_ALIASES[c.toLowerCase()];
	if (alias) c = alias;
	return c;
}

// "South Korea (Seoul)", "Tokyo (Japan)", "Paris, France, Europe", "Osaka Japan" → { city, country }
function parseDisplay(display) {
	const p = parseDisplayRaw(display);
	return { city: cleanCity(p.city), country: p.country };
}

function parseDisplayRaw(display) {
	let s = String(display || "").replace(/\s*-\s*Local( Region)?/gi, "").replace(/\s+/g, " ").trim();
	let m = /^(.*?)\s*\(([^)]*)\)\s*$/.exec(s);
	if (m) {
		const a = countryOf(m[1]);
		if (a.known) return { city: m[2].trim(), country: a.country };
		const b = countryOf(m[2]);
		return { city: m[1].trim(), country: b.known ? b.country : null };
	}
	const parts = s.split(",").map((x) => x.trim()).filter(Boolean);
	if (parts.length > 1) {
		const rest = parts.slice(1).map(countryOf).filter((x) => x.known && x.country);
		return { city: parts[0], country: rest.length ? rest[rest.length - 1].country : null };
	}
	const words = s.split(" ");
	for (let n = Math.min(2, words.length - 1); n >= 1; n--) {
		const c = countryOf(words.slice(-n).join(" "));
		if (c.known) return { city: words.slice(0, -n).join(" "), country: c.country };
	}
	const whole = countryOf(s);
	if (whole.known && whole.country) return { city: whole.country, country: null };
	return { city: s, country: null };
}

function mostCommon(values) {
	const count = new Map();
	values.filter(Boolean).forEach((v) => count.set(v, (count.get(v) || 0) + 1));
	let best = null;
	count.forEach((n, v) => {
		if (!best || n > best.n || (n === best.n && v.length < best.v.length)) best = { v, n };
	});
	return best ? best.v : "";
}

function continentOf(lat, lon) {
	if (lon < -30) return lat < 13 ? "South America" : "North America";
	if (lon < 65 && lat < 35) return "Middle East & Africa";
	if (lon < 45) return "Europe";
	return "Asia Pacific";
}

// 대표 좌표: 그 위치에서 가장 많은 CSP 리전이 쓰는 좌표(최빈). 겹치는 좌표가 없으면
// 다른 리전들과의 거리 합이 가장 작은 리전의 좌표(좌표가 잘못된 리전 하나에 끌려가지 않게)
function representativeCoords(members) {
	const count = new Map();
	members.forEach((m) => {
		const k = m.lat.toFixed(4) + "," + m.lon.toFixed(4);
		count.set(k, (count.get(k) || 0) + 1);
	});
	let mode = null;
	count.forEach((n, k) => { if (n >= 2 && (!mode || n > mode.n)) mode = { k, n }; });
	if (mode) {
		const m = members.find((x) => x.lat.toFixed(4) + "," + x.lon.toFixed(4) === mode.k);
		return { lat: m.lat, lon: m.lon };
	}
	// 거리 합이 같으면(리전 2개 등) display 에 나라까지 적힌 리전을 고른다(예 Stockholm, Sweden)
	let best = null;
	members.forEach((m) => {
		const sum = members.reduce((acc, o) => acc + distanceKm(m.lat, m.lon, o.lat, o.lon), 0);
		const named = parseDisplay(m.display).country ? 1 : 0;
		if (!best || sum < best.sum - 1e-6 || (Math.abs(sum - best.sum) <= 1e-6 && named > best.named)) best = { m, sum, named };
	});
	return { lat: best.m.lat, lon: best.m.lon };
}

// 등록 리전을 도시(위치) 단위로 묶는다.
// ① display 에서 뽑은 도시 이름이 같으면 한 위치 ② 이름이 달라도 대표 좌표가 LOCATION_MERGE_KM 안이면 합친다.
// 이름이 같으면 좌표가 멀어도(데이터 오류 등) 같은 위치로 둔다.
export function groupLocations(regions) {
	const byCity = new Map();
	regions.forEach((r) => {
		const parsed = parseDisplay(r.display);
		const city = parsed.city || r.region;
		const k = city.toLowerCase();
		if (!byCity.has(k)) byCity.set(k, { members: [], parsed: [] });
		byCity.get(k).members.push(r);
		byCity.get(k).parsed.push({ city, country: parsed.country });
	});
	let groups = [...byCity.values()].map((g) => ({ ...g, rep: representativeCoords(g.members) }));
	// 가까운 이름 묶음끼리 합친다(큰 묶음 쪽으로)
	let merged = true;
	while (merged) {
		merged = false;
		groups.sort((x, y) => y.members.length - x.members.length);
		outer:
		for (let i = 0; i < groups.length; i++) {
			for (let j = i + 1; j < groups.length; j++) {
				if (distanceKm(groups[i].rep.lat, groups[i].rep.lon, groups[j].rep.lat, groups[j].rep.lon) <= LOCATION_MERGE_KM) {
					groups[i].members.push(...groups[j].members);
					groups[i].parsed.push(...groups[j].parsed);
					groups[i].rep = representativeCoords(groups[i].members);
					groups.splice(j, 1);
					merged = true;
					break outer;
				}
			}
		}
	}
	const locations = groups.map((g) => {
		const { lat, lon } = g.rep;
		const parsed = g.parsed;
		const city = mostCommon(parsed.map((p) => p.city)) || g.members[0].region;
		// Singapore 처럼 도시가 곧 나라면 나라를 붙이지 않는다
		const country = countryOf(city).known ? "" : mostCommon(parsed.map((p) => p.country));
		const providers = [...new Set(g.members.map((m) => m.provider))]
			.sort((a, b) => (PROVIDER_LABELS[a] || a).localeCompare(PROVIDER_LABELS[b] || b));
		return {
			key: "loc:" + lat.toFixed(1) + "," + lon.toFixed(1),
			city, country,
			continent: continentOf(lat, lon),
			lat, lon,
			providers,
			members: g.members.map((m) => ({ provider: m.provider, regionId: m.region })),
		};
	});
	// 나라가 빠진 위치는 같은 도시 이름을 가진 다른 위치의 나라를 빌린다(예 Osaka → Osaka, Japan)
	locations.forEach((l) => {
		if (l.country || countryOf(l.city).known) return;
		const same = locations.find((o) => o !== l && o.city === l.city && o.country);
		if (same) l.country = same.country;
	});
	locations.forEach((l) => { l.name = l.country ? l.city + ", " + l.country : l.city; });
	const usedKeys = new Set();
	locations.forEach((l) => {
		let k = l.key;
		for (let n = 2; usedKeys.has(k); n++) k = l.key + "#" + n;
		l.key = k;
		usedKeys.add(k);
	});
	// 이름 기준으로 묶은 뒤에도 이름이 겹치면(다른 나라의 같은 도시 이름 등) 대표 리전 ID 를 덧붙여 구분한다
	const byName = new Map();
	locations.forEach((l) => byName.set(l.name, (byName.get(l.name) || 0) + 1));
	locations.forEach((l) => {
		if (byName.get(l.name) > 1) l.name += " (" + l.members.map((m) => m.regionId).sort()[0] + ")";
	});
	return locations;
}
function providerLabel(provider) {
	return PROVIDER_LABELS[provider] || String(provider || "").toUpperCase();
}

function providerSummary(providers) {
	const labels = providers.map(providerLabel);
	if (labels.length <= MAX_PROVIDER_LABELS) return labels.join(" · ");
	return labels.slice(0, MAX_PROVIDER_LABELS).join(" · ") + " +" + (labels.length - MAX_PROVIDER_LABELS);
}

function memberSummary(loc) {
	return loc.members
		.slice()
		.sort((a, b) => providerLabel(a.provider).localeCompare(providerLabel(b.provider)) || a.regionId.localeCompare(b.regionId))
		.map((m) => providerLabel(m.provider) + " " + m.regionId)
		.join(", ");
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

export function nearestLocation(locations, lat, lon) {
	let best = null;
	(locations || []).forEach((l) => {
		const d = distanceKm(lat, lon, l.lat, l.lon);
		if (!best || d < best.distanceKm) best = { location: l, distanceKm: d };
	});
	return best;
}

// 기본 위치: AWS ap-northeast-2 가 속한 위치 → 이름에 Seoul 이 들어간 위치 → 없으면 null(서울 좌표 사용)
function defaultSeoulLocation(locations) {
	return locations.find((l) => l.members.some((m) => m.provider === "aws" && m.regionId === "ap-northeast-2"))
		|| locations.find((l) => /seoul/i.test(l.name))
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

const PIN_STYLE = { fill: "#d63939", r: 7, stroke: "#ffffff", strokeWidth: 3, strokeOpacity: 1 };

// 공용 세계 지도(jsvectormap world_merc). 위치 선택 팝업과 Node Connection 탭이 같이 쓴다.
function createWorldMap(selector, options = {}) {
	return new jsVectorMap({
		selector,
		map: MAP_NAME,
		zoomButtons: true,
		zoomOnScroll: false,
		draggable: true,
		showTooltip: true,
		regionStyle: {
			initial: { fill: "#d5dae1" },
			hover: { fillOpacity: 1 },
		},
		markers: [],
		...options,
	});
}

// flag 가 붙은 핀을 모두 지우고 configs 로 다시 넣는다.
// jsvectormap 1.7 의 _markers[키] 는 { _uid, config, element } 라 config 로 찾는다(getConfig 는 없다).
// 핀은 항상 기존 마커 뒤(마지막 키)에 붙으므로 지우고 다시 넣어도 다른 마커 키와 겹치지 않는다.
// passThrough 면 핀이 아래 마커의 툴팁·클릭을 가리지 않게 마우스 이벤트를 통과시킨다.
function replacePins(map, flag, configs, { passThrough } = {}) {
	const markers = map._markers || {};
	Object.keys(markers)
		.filter((k) => markers[k] && markers[k].config && markers[k].config[flag])
		.forEach((k) => map.removeMarkers([k]));
	configs.forEach((c) => { c[flag] = true; });
	if (configs.length) map.addMarkers(configs);
	if (!passThrough) return;
	const after = map._markers || {};
	Object.keys(after)
		.filter((k) => after[k] && after[k].config && after[k].config[flag])
		.forEach((k) => {
			const shape = after[k].element && after[k].element.shape;
			if (shape && shape.node) shape.node.style.pointerEvents = "none";
		});
}

class RegionMapPicker {
	constructor(opts) {
		this.opts = opts;
		this.container = el(opts.container);
		this.panel = el(opts.panel) || this.container;
		this.selectId = opts.selectId;
		this.regions = [];
		this.locations = [];
		this.state = null; // { type: 'location'|'point', lat, lon, key?, label? }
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
			+ '<option value="" disabled>Loading locations...</option>'
			+ "</select>"
			+ '<button type="button" class="btn btn-outline-secondary" id="' + id + '-map-toggle" aria-expanded="false" aria-controls="' + id + '-map-panel">'
			+ '<i class="ti ti-map-2 me-1"></i>Map</button>'
			+ "</div>";
		this.panel.innerHTML =
			'<div class="small text-secondary region-map-picker-selected" id="' + id + '-selected"></div>'
			+ '<div class="region-map-picker-panel mt-2" id="' + id + '-map-panel" style="display:none">'
			+ '<div class="region-map-picker-map border rounded" id="' + id + '-map" style="height:400px"></div>'
			+ '<div class="d-flex flex-wrap gap-2 align-items-center small text-secondary mt-1" id="' + id + '-legend"></div>'
			+ '<div class="small text-secondary">Click a marker to select that location, or click anywhere else on the map to use that point.</div>'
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
			this.selectLocation(v);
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
			this.locations = groupLocations(this.regions);
		} catch (e) {
			console.error("regionMapPicker: failed to load connections", e);
			this.regions = [];
			this.locations = [];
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
		let html = '<option value="' + CUSTOM_VALUE + '" hidden>Custom point</option>';
		if (this.locations.length === 0) {
			html += '<option value="" disabled>No registered locations</option>';
		}
		CONTINENT_ORDER.forEach((continent) => {
			const list = this.locations.filter((l) => l.continent === continent)
				.sort((x, y) => x.name.localeCompare(y.name));
			if (list.length === 0) return;
			html += '<optgroup label="' + escapeHtml(continent) + '">';
			list.forEach((l) => {
				html += '<option value="' + escapeHtml(l.key) + '">'
					+ escapeHtml(l.name + " — " + providerSummary(l.providers)) + "</option>";
			});
			html += "</optgroup>";
		});
		this.select.innerHTML = html;
	}

	_renderLegend() {
		this.legendEl.innerHTML = '<span class="d-inline-flex align-items-center gap-1">'
			+ '<span class="d-inline-block rounded-circle" style="width:8px;height:8px;background:' + LOCATION_MARKER_COLOR + '"></span>'
			+ '<span class="d-inline-block rounded-circle" style="width:12px;height:12px;background:' + LOCATION_MARKER_COLOR + '"></span>'
			+ "Marker size = number of CSPs in the location</span>";
	}

	_applyDefault() {
		const l = defaultSeoulLocation(this.locations);
		if (l) {
			this.selectLocation(l.key, { silent: true });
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
		this.markerKeys = this.locations.map((l) => l.key);
		this.map = createWorldMap(this.mapEl, {
			regionStyle: {
				initial: { fill: "#d5dae1" },
				hover: { fillOpacity: 1, cursor: "crosshair" },
			},
			markerStyle: {
				initial: { fill: LOCATION_MARKER_COLOR, stroke: "#ffffff", strokeWidth: 1, strokeOpacity: 1, fillOpacity: 0.75 },
				hover: { cursor: "pointer", fillOpacity: 1 },
			},
			// 위치당 마커 1개, 크기 = 그 위치의 CSP 수
			markers: this.locations.map((l) => ({
				name: l.name,
				coords: [l.lat, l.lon],
				style: { initial: { r: 3 + l.providers.length } },
			})),
			onMarkerTooltipShow(event, tooltip, index) {
				const loc = self.locations[Number(index)];
				if (!loc) return; // 선택 위치 핀은 기본 문구
				tooltip.text("<strong>" + escapeHtml(loc.name) + "</strong><br>"
					+ loc.members
						.slice()
						.sort((a, b) => providerLabel(a.provider).localeCompare(providerLabel(b.provider)))
						.map((m) => escapeHtml(providerLabel(m.provider) + " " + m.regionId))
						.join("<br>"), true);
			},
			onMarkerClick(event, index) {
				const key = self.markerKeys[Number(index)];
				if (!key) return; // 선택 위치 핀
				self.userChose = true;
				self.selectLocation(key);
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

	selectLocation(key, { silent } = {}) {
		const l = this.locations.find((x) => x.key === key);
		if (!l) return;
		if (!silent) this.userChose = true;
		this.state = { type: "location", key: l.key, lat: l.lat, lon: l.lon };
		this._commit("Selected: " + l.name + " " + formatCoords(l.lat, l.lon) + " · " + memberSummary(l));
	}

	selectPoint(lat, lon, { silent, label } = {}) {
		lat = Number(lat); lon = Number(lon);
		if (!Number.isFinite(lat) || !Number.isFinite(lon)) return;
		if (!silent) this.userChose = true;
		this.state = { type: "point", lat, lon, label };
		const near = nearestLocation(this.locations, lat, lon);
		let text = (label ? label + " " : "Point ") + formatCoords(lat, lon);
		if (near) {
			text += " · Nearest location: " + near.location.name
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
		if (this.state.type === "location") {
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
		// 위치 마커와 같은 좌표면 jsvectormap 이 중복으로 보고 건너뛰므로 아주 조금 비켜 둔다
		this.pinConfig = {
			name: "Selected location",
			coords: [this.state.lat + 0.0001, this.state.lon + 0.0001],
			style: { initial: { ...PIN_STYLE } },
		};
		replacePins(this.map, "isSelectedPin", [this.pinConfig], { passThrough: true });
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

// 읽기 전용 위치 지도(예 Infra Node 상세의 Connection 탭).
//   showLocationMap({ map: 지도 요소, caption: 캡션 요소, points: [{ lat, lon, label }] })
// 좌표가 없으면 지도 대신 "Location not available". 지도 클릭으로 아무것도 바뀌지 않는다.
// 숨은 탭에서 부르면 크기가 0 이라 그리지 않고 기억해 두었다가, 탭이 보일 때 refreshLocationMap 으로 그린다.
// 다시 부르면 이전 핀을 지우고 새 핀만 남긴다(같은 좌표는 핀 1개).
export function showLocationMap({ map: mapTarget, caption: captionTarget, points }) {
	const mapEl = el(mapTarget);
	if (!mapEl) return;
	const valid = [];
	const seen = new Set();
	(points || []).forEach((p) => {
		const lat = Number(p && p.lat);
		const lon = Number(p && p.lon);
		if (!Number.isFinite(lat) || !Number.isFinite(lon) || (lat === 0 && lon === 0)) return;
		const k = lat.toFixed(4) + "," + lon.toFixed(4);
		if (seen.has(k)) return;
		seen.add(k);
		valid.push({ lat, lon, label: p.label || "" });
	});
	mapEl.__locationState = { points: valid, caption: el(captionTarget) };
	renderLocationMap(mapEl);
}

export function refreshLocationMap(mapTarget) {
	const mapEl = el(mapTarget);
	if (mapEl && mapEl.__locationState) renderLocationMap(mapEl);
}

function renderLocationMap(mapEl) {
	const { points, caption } = mapEl.__locationState;
	const holder = mapEl.__locationEmpty || (mapEl.__locationEmpty = (() => {
		const d = document.createElement("div");
		d.className = "text-secondary small py-4 text-center";
		d.textContent = "Location not available";
		d.style.display = "none";
		mapEl.parentNode.insertBefore(d, mapEl);
		return d;
	})());
	if (caption) {
		caption.textContent = points.map((p) => p.label + " " + formatCoords(p.lat, p.lon)).join(" | ");
	}
	if (points.length === 0) {
		mapEl.style.display = "none";
		holder.style.display = "";
		return;
	}
	holder.style.display = "none";
	mapEl.style.display = "";
	if (!mapEl.offsetWidth) return; // 숨은 탭: 보일 때 refreshLocationMap
	if (!mapEl.__locationMap) {
		mapEl.__locationMap = createWorldMap(mapEl, {});
	} else {
		mapEl.__locationMap.updateSize();
	}
	const map = mapEl.__locationMap;
	replacePins(map, "isLocationPin", points.map((p) => ({
		name: (p.label ? p.label + " " : "") + formatCoords(p.lat, p.lon),
		coords: [p.lat, p.lon],
		style: { initial: { ...PIN_STYLE } },
	})));
	// 핀 1개면 그 위치로 확대, 여러 개면 세계 전체 그대로
	if (points.length === 1) {
		map.setFocus({ coords: [points[0].lat, points[0].lon], scale: 3, animate: false });
	}
}
