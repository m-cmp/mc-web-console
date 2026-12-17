import { TabulatorFull as Tabulator } from "tabulator-tables";
import { notify } from "../../../common/utils/resultModal.js";

var returnFunction;// popup인 경우에는 callback function으로 param을 전달해야 한다.
var recommendTable;

var recommendVmSpecListObj = new Object();


export function initServerRecommendation(callbackfunction) {
	initRecommendSpecTable();

	// return function 정의
	if (callbackfunction != undefined) {
		returnFunction = callbackfunction;
	}

	// 위치(Priority location) 선택: 등록 리전 select + 접이식 지도 → #latitude/#longitude
	const regionMapPicker = webconsolejs["common/component/regionMapPicker"];
	if (regionMapPicker) {
		regionMapPicker.createRegionMapPicker({
			container: "#spec-region-picker",
			panel: "#spec-region-picker-panel",
			selectId: "assistRecommendSpecConnectionName",
			latInput: "#latitude",
			lonInput: "#longitude",
			modal: "#spec-search",
		});
	} else {
		console.error("regionMapPicker module not found");
	}

	// 팝업 열릴 때마다 provider 체크박스 초기화 (All 체크, 나머지 해제)
	const modalEl = document.getElementById('spec-search');
	if (modalEl) {
		modalEl.addEventListener('shown.bs.modal', function () {
			document.querySelectorAll('.spec-provider-check').forEach(cb => cb.checked = false);
			const allCb = document.getElementById('spec-provider-all');
			if (allCb) allCb.checked = true;
		});
	}
}

// 값이 없거나 0/-1인 숫자 필드는 "-"로 표시
function dashIfEmpty(cell) {
	var v = cell.getValue();
	if (v === undefined || v === null || v === "" || v === 0 || v === -1) {
		return "-";
	}
	return v;
}

// 결과 표 페이지 표시: "Page 2 of 200 · 1000 results", 0건이면 "0 results"
function specPageCounter(pageSize, currentRow, currentPage, totalRows, totalPages) {
	if (!totalRows) return "0 results";
	return "Page " + currentPage + " of " + totalPages + " · " + totalRows + " results";
}

function initRecommendSpecTable() {
	// fitColumns는 전체 칼럼을 컨테이너 폭에 압축해 가로 스크롤이 생기지 않음 → fitData로 전환
	var tableObjParams = {
		layout: "fitData",
		paginationCounter: specPageCounter,
	};

	var columns = [
		{
			formatter: "rowSelection",
			titleFormatter: "rowSelection",
			vertAlign: "middle",
			hozAlign: "center",
			headerHozAlign: "center",
			headerSort: false,
			width: 60,
		},
		{
			title: "connectionName",
			field: "connectionName",
			headerSort: false,
			visible: false
		},
		{
			title: "PROVIDER",
			field: "providerName",
			vertAlign: "middle",
			hozAlign: "center",
			headerHozAlign: "center",
			headerSort: true,
			maxWidth: 100,
		},
	{
		title: "REGION",
		field: "regionName",
		vertAlign: "middle",
		minWidth: 140,
	},
	{
		title: "SPEC NAME",
		field: "cspSpecName",
		vertAlign: "middle",
		hozAlign: "left",
		minWidth: 200,
		headerSort: true,
		tooltip: true
	},
	{
		title: "PRICE",
		field: "costPerHour",
		vertAlign: "middle",
		hozAlign: "center",
	},
		{
			title: "MEMORY",
			field: "memoryGiB",
			vertAlign: "middle",
			hozAlign: "center",
			maxWidth: 150,
		},
	{
		title: "VCPU",
		field: "vCPU",
		vertAlign: "middle",
		hozAlign: "center",
		headerHozAlign: "center",
		maxWidth: 80,
	},
	{
		title: "ARCHITECTURE",
		field: "architecture",
		vertAlign: "middle",
		hozAlign: "center",
		formatter: dashIfEmpty,
	},
	{
		title: "DISK (GB)",
		field: "diskSizeGB",
		vertAlign: "middle",
		hozAlign: "center",
		formatter: dashIfEmpty,
	},
	{
		title: "ROOT DISK",
		field: "rootDiskType",
		vertAlign: "middle",
		hozAlign: "center",
		formatter: function (cell) {
			var row = cell.getRow().getData();
			var type = row.rootDiskType;
			var size = row.rootDiskSize;
			if (!type && (!size || size <= 0)) {
				return "-";
			}
			if (size && size > 0) {
				return (type ? type + " " : "") + size + " GB";
			}
			return type;
		},
	},
	{
		title: "NET BW (Gbps)",
		field: "netBwGbps",
		vertAlign: "middle",
		hozAlign: "center",
		formatter: dashIfEmpty,
	},
	{
		title: "GPU",
		field: "acceleratorModel",
		vertAlign: "middle",
		hozAlign: "center",
		formatter: function (cell) {
			var row = cell.getRow().getData();
			var model = row.acceleratorModel;
			if (!model || model === "NA" || row.acceleratorType === "") {
				return "-";
			}
			var count = row.acceleratorCount;
			return count && count > 1 ? model + " x" + count : model;
		},
	},
	{
		title: "GPU MEM (GB)",
		field: "acceleratorMemoryGB",
		vertAlign: "middle",
		hozAlign: "center",
		formatter: dashIfEmpty,
	},
	{
		title: "SCORE",
		field: "evaluationScore10",
		vertAlign: "middle",
		hozAlign: "center",
	}
	];

	//recommendTable = setSpecTabulator("spec-table", tableObjParams, columns);
	// applySpecInfo()는 항상 recommendSpecs[0]만 사용하므로 단일 선택으로 강제한다.
	// 다중 선택 상태로 두면 이전에 체크된 행이 재검색/재선택 후에도 남아있어 Apply가 옛 spec을 다시 적용하는 결함이 생긴다(PMK WEB-BUG-073과 동일 원인).
	recommendTable = webconsolejs["common/util"].setTabulator("spec-table", tableObjParams, columns, false);
	window.recommendTable = recommendTable; // window 객체에 할당

	recommendTable.on("rowSelectionChanged", function (data, rows) {

		updateSelectedRows(data)
	});

}

// function setSpecTabulator(
// 	tableObjId,
// 	tableObjParamMap,
// 	columnsParams,
// 	isMultiSelect
// ) {
// 	var placeholder = "No Data";
// 	var pagination = "local";
// 	var paginationSize = 5;
// 	var paginationSizeSelector = [5, 10, 15, 20];
// 	var movableColumns = true;
// 	var columnHeaderVertAlign = "middle";
// 	var paginationCounter = "rows";
// 	var layout = "fitColumns";

// 	if (tableObjParamMap.hasOwnProperty("placeholder")) {
// 		placeholder = tableObjParamMap.placeholder;
// 	}

// 	if (tableObjParamMap.hasOwnProperty("pagination")) {
// 		pagination = tableObjParamMap.pagination;
// 	}

// 	if (tableObjParamMap.hasOwnProperty("paginationSize")) {
// 		paginationSize = tableObjParamMap.paginationSize;
// 	}

// 	if (tableObjParamMap.hasOwnProperty("paginationSizeSelector")) {
// 		paginationSizeSelector = tableObjParamMap.paginationSizeSelector;
// 	}

// 	if (tableObjParamMap.hasOwnProperty("movableColumns")) {
// 		movableColumns = tableObjParamMap.movableColumns;
// 	}

// 	if (tableObjParamMap.hasOwnProperty("columnHeaderVertAlign")) {
// 		columnHeaderVertAlign = tableObjParamMap.columnHeaderVertAlign;
// 	}

// 	if (tableObjParamMap.hasOwnProperty("paginationCounter")) {
// 		paginationCounter = tableObjParamMap.paginationCounter;
// 	}

// 	if (tableObjParamMap.hasOwnProperty("layout")) {
// 		layout = tableObjParamMap.layout;
// 	}

// 	var tabulatorTable = new Tabulator("#" + tableObjId, {
// 		//ajaxURL:"http://localhost:3000/operations/mcimng?option=status",
// 		placeholder,
// 		pagination,
// 		paginationSize,
// 		paginationSizeSelector,
// 		movableColumns,
// 		columnHeaderVertAlign,
// 		paginationCounter,
// 		layout,
// 		columns: columnsParams,
// 		selectableRows: isMultiSelect == false ? 1 : true,
// 		selectable: true,
// 	});
//     console.log("tabulator Table ", tabulatorTable)
// 	return tabulatorTable;
// }

var recommendSpecs = [];

function updateSelectedRows(data) {
	recommendSpecs = []; // 선택된 행의 데이터를 초기화

	data.forEach(function (rowData) {
		recommendSpecs.push(rowData);
	});

}

// Spec 조건 범위 검사: 문자열이 아니라 숫자로 비교한다(예 '16' < '8' 오판 방지). 빈 값은 검사하지 않는다.
function isInvalidRange(minVal, maxVal) {
	if (minVal === "" || maxVal === "" || minVal == null || maxVal == null) return false;
	const min = Number(minVal);
	const max = Number(maxVal);
	return Number.isFinite(min) && Number.isFinite(max) && max < min;
}

function notifyInvalidRange(label) {
	notify("warning", label + ": maximum value is less than minimum value.");
}

const NO_SPEC_MESSAGE = "No specs match the conditions.";
const SPEC_SEARCH_FAILED_MESSAGE = "Failed to search specs.";

// 결과 표가 비었을 때 보이는 문구를 바꾼다(0건 / 조회 실패 구분).
// Tabulator 는 빈 표를 그릴 때마다 options.placeholder 로 문구를 새로 만들므로 옵션을 바꾸고, 지금 보이는 문구도 맞춘다.
function setSpecTablePlaceholder(table, text) {
	if (!table) return;
	if (table.options) table.options.placeholder = text;
	const el = table.element && table.element.querySelector(".tabulator-placeholder-contents");
	if (el) el.textContent = text;
}

// recommened Vm 조회
export async function getRecommendVmInfo() {

	var memoryMinVal = $("#assist_min_memory").val()
	var memoryMaxVal = $("#assist_max_memory").val()

	var cpuMinVal = $("#assist_min_cpu").val()
	var cpuMaxVal = $("#assist_max_cpu").val()

	var costMinVal = $("#assist_min_cost").val()
	var costMaxVal = $("#assist_max_cost").val()

	var lon = $("#longitude").val()
	var lat = $("#latitude").val()

	var acceleratorType = $("#assist_accelerator_type").val()
	var acceleratorModel = $("#assist_gpu_model").val()
	var acceleratorCountMin = $("#assist_gpu_count_min").val()
	var acceleratorCountMax = $("#assist_gpu_count_max").val()
	var acceleratorMemoryMin = $("#assist_gpu_memory_min").val()
	var acceleratorMemoryMax = $("#assist_gpu_memory_max").val()

	var policyArr = new Array();
	//TODO type이 추가 정의되면 type별 분기 추가
	if (acceleratorType != "") {
		var filterPolicy = {

			"condition": [
				{
					"operand": acceleratorType
				}
			],
			"metric": "acceleratorType"
		}
		policyArr.push(filterPolicy)

		if (acceleratorCountMin != "" || acceleratorCountMax != "") {

			if (isInvalidRange(acceleratorCountMin, acceleratorCountMax)) {
				notifyInvalidRange("GPU count")
				return
			}

			if (acceleratorCountMin === "") {
				acceleratorCountMin = "0";
			}

			if (acceleratorCountMax === "") {
				acceleratorCountMax = "0";
			}

			var filterPolicy = {

				"condition": [
					{
						"operand": acceleratorCountMax,
						"operator": "<="
					},
					{
						"operand": acceleratorCountMin,
						"operator": ">="
					}
				],
				"metric": "acceleratorCount",
			}
			policyArr.push(filterPolicy)
		}

		if (acceleratorMemoryMin != "" || acceleratorMemoryMax != "") {

			if (isInvalidRange(acceleratorMemoryMin, acceleratorMemoryMax)) {
				notifyInvalidRange("GPU memory")
				return
			}

			if (acceleratorMemoryMin === "") {
				acceleratorMemoryMin = "0";
			}

			if (acceleratorMemoryMax === "") {
				acceleratorMemoryMax = "0";
			}
			var filterPolicy = {

				"condition": [
					{
						"operand": acceleratorMemoryMax,
						"operator": "<=",
					},
					{
						"operand": acceleratorMemoryMin,
						"operator": ">=",
					}
				],
				"metric": "acceleratorMemoryGB",
			}
			policyArr.push(filterPolicy)
		}
	}

	if (acceleratorModel != "") {
		var filterPolicy = {

			"condition": [
				{
					"operand": acceleratorModel
				}
			],
			"metric": "acceleratorModel"
		}
		policyArr.push(filterPolicy)
	}

	// Architecture 필터링 추가
	var architectureVal = $("#assist_architecture").val()
	if (architectureVal != "") {
		var filterPolicy = {
			"condition": [
				{
					"operand": architectureVal
				}
			],
			"metric": "architecture"
		}
		policyArr.push(filterPolicy)
	}

	if (cpuMinVal != "" || cpuMaxVal != "") {

		if (isInvalidRange(cpuMinVal, cpuMaxVal)) {
			notifyInvalidRange("vCPU")
			return
		}

		if (cpuMinVal === "") {
			cpuMinVal = "0";
		}

		if (cpuMaxVal === "") {
			cpuMaxVal = "0";
		}
		var filterPolicy = {

			"condition": [
				{
					"operand": cpuMaxVal,
					"operator": "<="
				},
				{
					"operand": cpuMinVal,
					"operator": ">="
				}
			],
			"metric": "vCPU",
		}
		policyArr.push(filterPolicy)
	}

	if (memoryMinVal != "" || memoryMaxVal != "") {

		if (isInvalidRange(memoryMinVal, memoryMaxVal)) {
			notifyInvalidRange("Memory")
			return
		}

		if (memoryMinVal === "") {
			memoryMinVal = "0";
		}

		if (memoryMaxVal === "") {
			memoryMaxVal = "0";
		}
		var filterPolicy = {

			"condition": [
				{
					"operand": memoryMaxVal,
					"operator": "<="
				},
				{
					"operand": memoryMinVal,
					"operator": ">="
				}
			],
			"metric": "memoryGiB",
		}
		policyArr.push(filterPolicy)
	}

	if (costMinVal != "" || costMaxVal != "") {

		if (isInvalidRange(costMinVal, costMaxVal)) {
			notifyInvalidRange("Cost")
			return
		}

		if (costMinVal === "") {
			costMinVal = "0";
		}

		if (costMaxVal === "") {
			costMaxVal = "0";
		}
		var filterPolicy = {

			"condition": [
				{
					"operand": costMaxVal,
					"operator": "<="
				},
				{
					"operand": costMinVal,
					"operator": ">="
				}
			],
			"metric": "costPerHour",
		}
		policyArr.push(filterPolicy)
	}

	// provider filter
	const allProviderChecked = document.getElementById('spec-provider-all')?.checked !== false;
	if (!allProviderChecked) {
		const selectedProviders = [...document.querySelectorAll('.spec-provider-check:checked')]
			.map(cb => cb.value);
		if (selectedProviders.length > 0) {
			policyArr.push({
				"metric": "providerName",
				"condition": selectedProviders.map(p => ({ "operator": "==", "operand": p }))
			});
		}
	}

	//
	var priorityArr = new Array();

	if (lat && lon) {
		var priorityPolicy = {
			"metric": "location",
			"parameter": [
				{
					"key": "coordinateClose",
					"val": [lat + "/" + lon]
				}
			],
			"weight": 0.3
		};
		priorityArr.push(priorityPolicy);
	}
	const data = {
		request: {
			"filter": {
				"policy": policyArr
			},
			"limit": 1000,
			"priority": {
				"policy": priorityArr,
			}
		}
	}
	
	const loadingEl = document.getElementById('spec-search-loading');
	if (loadingEl) loadingEl.style.display = 'block';
	try {
		var respData = await webconsolejs["common/api/services/infra_api"].mciRecommendVm(data);
		if (!respData || !respData.status || respData.status.code != 200) {
			console.error("RecommendSpec failed", respData)
			setSpecTablePlaceholder(recommendTable, SPEC_SEARCH_FAILED_MESSAGE)
			await recommendTable.setData([])
			notify("error", SPEC_SEARCH_FAILED_MESSAGE)
			return
		}
		recommendVmSpecListObj = Array.isArray(respData.responseData) ? respData.responseData : []
		setSpecTablePlaceholder(recommendTable, NO_SPEC_MESSAGE)
		await recommendTable.setData(recommendVmSpecListObj)
		if (recommendVmSpecListObj.length === 0) {
			notify("warning", NO_SPEC_MESSAGE)
		}
	} catch (error) {
		console.error("RecommendSpec failed", error)
		setSpecTablePlaceholder(recommendTable, SPEC_SEARCH_FAILED_MESSAGE)
		await recommendTable.setData([])
		notify("error", SPEC_SEARCH_FAILED_MESSAGE)
	} finally {
		if (loadingEl) loadingEl.style.display = 'none';
	}

}

// apply 클릭시 데이터 SET
// returnSpecInfo()
export async function applySpecInfo() {
	var selectedSpecs = recommendSpecs[0]

	// pre-release -> mode = express 고정
	//caller == "express"

	var provider = selectedSpecs.providerName
	var connectionName = selectedSpecs.connectionName
	var specName = selectedSpecs.cspSpecName
	var commonSpecId = selectedSpecs.id // common specid for create dynamic mci
	
	// spec 정보에서 osArchitecture 추출
	var osArchitecture = "x86_64"; // 기본값
	
	// API 응답에서 architecture 정보 추출
	if (selectedSpecs.architecture) {
		osArchitecture = selectedSpecs.architecture;
	} else if (selectedSpecs.keyValueList) {
		// keyValueList에서 architecture 정보 찾기
		for (var i = 0; i < selectedSpecs.keyValueList.length; i++) {
			var kv = selectedSpecs.keyValueList[i];
			if (kv.key === "CpuArchitecture" || kv.key === "CpuArchitectureType" || kv.key === "Architecture") {
				osArchitecture = kv.value;
				break;
			}
		}
	} else {
		console.error("No architecture information found in spec data");
	}
	
	// 부모 폼에 전달할 데이터 객체 생성
	var returnObject = {}
	returnObject.provider = provider
	returnObject.connectionName = connectionName
	returnObject.specName = specName
	returnObject.commonSpecId = commonSpecId
	returnObject.osArchitecture = osArchitecture
	returnObject.regionName = selectedSpecs.regionName

	eval(returnFunction)(returnObject);
	

}



// TODO: 스펙 선택 시 사용가능한 이미지의 개수가 두개 이상일 때 선택하는 UI 추가 구현 필요
// 이미지 추천 모달로 대체되었으므로 주석 처리
/*
async function availableVMImageBySpec(id) {

	var imageIds = []
	var commonimageId = [] // params for create dynamic mci 

	const data = {
		request: {
			"commonSpec": [
				id
			]

		}
	}

	var controller = "/api/" + "mc-infra-manager/" +"Postmcidynamiccheckrequest";
	const response = await webconsolejs["common/api/http"].commonAPIPost(
		controller,
		data
	);

	// TODO: 스펙 선택 시 사용가능한 이미지의 개수가 두개 이상일 때 선택하는 UI 추가 구현 필요
	// image ID 추출
	response.data.responseData.reqCheck.forEach(function (req) {
		req.image.forEach(function (img) {
			imageIds.push(img.guestOS);
			commonimageId.push(img.id);
		});
	});

	// TODO : dynamiccheckrequest api 오류 : 20.04 이미지는 spider에서 제공하지 않음
	// 임시로 3번 째 22.04 사용중

	// $("#ep_commonImageId").val(commonimageId[0])
	$("#ep_commonImageId").val(commonimageId[2])

	console.log("Image IDs:", imageIds);
	console.log("firstImageId", imageIds[0])
	console.log("commonImageid : ", commonimageId[0])

	return imageIds[0]
}
*/

export function filterByProvider(provider) {
	if (!recommendVmSpecListObj || recommendVmSpecListObj.length === 0) {
		return;
	}
	if (provider === "") {
		recommendTable.setData(recommendVmSpecListObj);
	} else {
		var filteredData = recommendVmSpecListObj.filter(function(item) {
			return item.providerName && item.providerName.toLowerCase() === provider.toLowerCase();
		});
		recommendTable.setData(filteredData);
	}
}

export function onProviderAllChange(allCheckbox) {
	if (allCheckbox.checked) {
		document.querySelectorAll('.spec-provider-check').forEach(cb => cb.checked = false);
	} else {
		// All을 직접 해제하면 아무것도 선택 안 된 상태 방지 — All로 복원
		const anyChecked = [...document.querySelectorAll('.spec-provider-check')].some(cb => cb.checked);
		if (!anyChecked) allCheckbox.checked = true;
	}
}

export function onProviderCheckChange() {
	const anyChecked = [...document.querySelectorAll('.spec-provider-check')].some(cb => cb.checked);
	const allCb = document.getElementById('spec-provider-all');
	if (allCb) allCb.checked = !anyChecked;
}

// 전역 객체에 함수 등록
if (typeof webconsolejs === 'undefined') {
	webconsolejs = {};
}
if (typeof webconsolejs['partials/operation/manage/serverrecommendation'] === 'undefined') {
	webconsolejs['partials/operation/manage/serverrecommendation'] = {};
}

webconsolejs['partials/operation/manage/serverrecommendation'].initServerRecommendation = initServerRecommendation;
webconsolejs['partials/operation/manage/serverrecommendation'].getRecommendVmInfo = getRecommendVmInfo;
webconsolejs['partials/operation/manage/serverrecommendation'].applySpecInfo = applySpecInfo;
webconsolejs['partials/operation/manage/serverrecommendation'].filterByProvider = filterByProvider;
webconsolejs['partials/operation/manage/serverrecommendation'].onProviderAllChange = onProviderAllChange;
webconsolejs['partials/operation/manage/serverrecommendation'].onProviderCheckChange = onProviderCheckChange;
