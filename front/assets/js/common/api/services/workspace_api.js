// default workspace에서 sessionstorage를 사용하지 않을때, 아래에서 리턴값 재정의
// workspace 만
export function getCurrentWorkspace() {
  const currWs = webconsolejs["common/storage/sessionstorage"].getSessionCurrentWorkspace()
  return currWs
}

export function setCurrentWorkspace(workspace) {
  webconsolejs["common/storage/sessionstorage"].setSessionCurrentWorkspace(workspace)
}

export function getCurrentProject() {
  return webconsolejs["common/storage/sessionstorage"].getSessionCurrentProject()
}

export function setCurrentProject(project) {
  webconsolejs["common/storage/sessionstorage"].setSessionCurrentProject(project)
}

// 현재 선택된 project의 nsId — 세션에 저장된 project object가 정본이다.
// 액션·모달 도중 nsId가 필요하면 navbar의 workspaceProjectInit()을 다시 부르지 말고 이것을 쓴다.
// (workspaceProjectInit()은 셀렉트를 재구성하는 초기화 루틴이라, 세션이 비어 있으면
//  현재 프로젝트를 지워 nsId가 ""로 전송된다.)
// 세션 키는 NsId, workspaceProjectInit() 반환값은 nsId 로 표기가 다르다.
// 세션이 비어 있으면 화면 상단 project 셀렉트에 선택돼 있는 값으로 보완한다
// (사용자에게 보이는 선택과 어긋나지 않도록 — navbar의 change 핸들러와 같은 규칙).
export function getSelectedNsId() {
  const project = getCurrentProject();
  const fromSession = project ? (project.NsId || project.nsId || "") : "";
  if (fromSession) return fromSession;

  const prjSel = document.getElementById("select-current-project");
  if (!prjSel || !prjSel.value) return "";
  const opt = prjSel.options[prjSel.selectedIndex];
  if (!opt) return "";
  return opt.getAttribute("data-nsid") || opt.textContent || "";
}

// getSelectedNsId()와 같되, 세션·셀렉트 어디에도 없으면 토스트로 알린다. 호출부는 "" 이면 중단한다.
export function requireSelectedNsId() {
  const nsId = getSelectedNsId();
  if (!nsId) {
    const toast = webconsolejs["common/utils/toast"];
    toast.showToast(toast.TOAST_TYPES.ERROR, "Please select a project first");
  }
  return nsId;
}

// 세션에서 workspace project 목록 찾기
function getWorkspaceProjectList() {
  webconsolejs["common/storage/sessionstorage"].getSessionWorkspaceProjectList();
}

// 세션에 workspace project 목록 저장
function setWorkspaceProjectList(workspaceProjectList) {
  webconsolejs["common/storage/sessionstorage"].setSessionWorkspaceProjectList(workspaceProjectList)
}

// user의 workspace 목록만 추출
export function getUserWorkspaceList() {
  return webconsolejs["common/storage/sessionstorage"].getSessionWorkspaceList()
}

// tumblebug 공통 자원(spec, image 등)용 ns. workspace에 매핑돼 있어도 사용자가 작업 project로 고를 대상이 아니므로
// 상단 Project 목록 등에서 뺀다. project 이름은 바뀔 수 있어 nsid로 판단한다.
const SYSTEM_NS = "system";

function excludeSystemProjects(projectList) {
  if (!Array.isArray(projectList)) return projectList;
  return projectList.filter(p => (p?.nsid || p?.NsId || p?.ns_id) !== SYSTEM_NS);
}

export async function getUserProjectList(workspaceId) {
  var projectList = excludeSystemProjects(await webconsolejs["common/storage/sessionstorage"].getSessionProjectList(workspaceId))
  // const projectList = [{
  //   id: "Default",
  //   name: "Default",
  //   description: "Default Project",
  //   ns_id: "Default"
  // }];
  return projectList
}

/////////////////////////////////////

// 유저의 workspace 목록 조회
async function getWorkspaceProjectListByUserToken() {
  const response = await webconsolejs["common/api/http"].commonAPIPost('/api/mc-iam-manager/listUserWorkspaces')
  return response.data.responseData
}

// IAM listUserWorkspaces 는 한 워크스페이스에 역할이 여러 개면 같은 워크스페이스를 역할 수만큼 돌려준다 → id 기준으로 한 번만
function dedupeWorkspacesById(list) {
  const seen = new Set();
  return (Array.isArray(list) ? list : []).filter((ws) => {
    const key = String(ws?.id ?? ws?.ID ?? '');
    if (!key || seen.has(key)) return !key; // id 가 없는 항목은 그대로 둔다
    seen.add(key);
    return true;
  });
}

///////////////////////////////////////
// forceRefresh: 세션 캐시를 무시하고 다시 조회한다(navbar refresh 버튼).
// 로그인 이후 추가·매핑된 workspace/project는 캐시에 없으므로 다시 조회해야 반영된다.
// 조회에 실패하면 기존 캐시를 그대로 쓴다.
export async function getWorkspaceListByUser(forceRefresh = false) {
  var workspaceList = [];
  // 세션에서 찾기
  let userWorkspaceList = await webconsolejs["common/storage/sessionstorage"].getSessionWorkspaceProjectList();
  const hasCache = Array.isArray(userWorkspaceList) && userWorkspaceList.length > 0;

  // sessionStorage에 데이터가 없거나 빈 배열인 경우, 또는 강제 갱신인 경우 API 호출
  if (forceRefresh || !hasCache) {
    try {
      // workspace 목록, project 목록 조회
      var userWorkspaceProjectList = dedupeWorkspacesById(await getWorkspaceProjectListByUserToken());

      if (userWorkspaceProjectList && Array.isArray(userWorkspaceProjectList) && userWorkspaceProjectList.length > 0) {
        setWorkspaceProjectList(userWorkspaceProjectList);
        userWorkspaceProjectList.forEach(item => {
          workspaceList.push(item);
        });
        // 새로 조회한 경우 저장된 curworkspace, curproject 는 초기화
        setCurrentWorkspace("");
        setCurrentProject("");
        return workspaceList;
      }
      console.warn("No workspace data available for user");
    } catch (error) {
      console.error("Failed to fetch workspace list:", error);
    }
    // 조회 실패·빈 응답: 캐시가 있으면 그대로 쓰고, 없으면 빈 배열 (에러는 아니므로 조용히 처리)
    return hasCache ? dedupeWorkspacesById(userWorkspaceList) : [];
  } else {
    dedupeWorkspacesById(userWorkspaceList).forEach(item => {
      workspaceList.push(item);
    });
  }
  return workspaceList;
}

// workspace에 매핑된 project목록 조회
export async function getProjectListByWorkspaceId(workspaceId) {
  console.debug("getProjectListByWorkspaceId", workspaceId)
  // let userId = document.getElementById("userid").value
  let requestObject = {
    "pathParams": {
      "workspaceId": workspaceId
    }
  }
  let projectList = [];
  try {
    const response = await webconsolejs["common/api/http"].commonAPIPost('/api/mc-iam-manager/listUserProjectsByWorkspace', requestObject)
    let data = response.data.responseData.projects
    console.debug("GetWPmappingListByWorkspaceId data :", data)
    excludeSystemProjects(data).forEach(item => {
      console.debug(item)
      projectList.push(item);
    });
    // 페이지 로드 시 project 목록은 세션 캐시(projectList_<wsId>)에서 읽으므로,
    // 실시간으로 조회한 목록을 캐시에도 반영해 화면 이동 후에도 같은 목록이 보이게 한다.
    webconsolejs["common/storage/sessionstorage"].setSessionProjectList(workspaceId, JSON.stringify(projectList));
  } catch (error) {
    // commonAPIPost는 403(권한 부족) 등 에러 응답을 throw로 전파한다.
    // 여기서 잡지 않으면 project select box 갱신 로직 전체가 중단되어
    // "원인 불명의 빈 project 셀렉터"로 보이므로, 빈 목록으로 조용히 복구한다.
    // (403은 commonAPIPost가 이미 토스트로 안내하므로 중복 알림하지 않는다.)
    console.warn("Failed to fetch project list for workspace:", workspaceId, error);
    return [];
  }

  return projectList;
}

export function getUserWorkspaceProjectList() {
  return webconsolejs["common/storage/sessionstorage"].getSessionWorkspaceProjectList()
}

export function setUserWorkspaceProjectList(workspaceProjectList) {
  webconsolejs["common/storage/sessionstorage"].setSessionWorkspaceProjectList(workspaceProjectList)
}

// workspace project List
export function getCurrentWorkspaceProjectList() {
  return webconsolejs["common/storage/sessionstorage"].getSessionWorkspaceProjectList()
}

export function setCurrentWorkspaceProjectList(v) {
  webconsolejs["common/storage/sessionstorage"].setSessionWorkspaceProjectList(v)
}

export function clearCurrentWorkspaceProject() {
  webconsolejs["common/storage/sessionstorage"].clearSessionCurrentWorkspaceProject()
}

/////////////////////// component util //////////////////////////
// workspaceList select에 set.
//function updateWsSelectBox(workspaceList) {

// navbar에 있는 workspace select 에 workspace 목록 set
// 만약 curworkspaceid가 있으면 selected 하도록
// session에서 꺼내쓰려고 했으나 그냥 param으로 받는게 함.
export function setWorkspaceSelectBox(workspaceList, curWorkspaceId) {
  let workspaceListselectBox = document.getElementById("select-current-workspace");

  while (workspaceListselectBox.options.length > 0) {
    workspaceListselectBox.remove(0);
  }
  var workspaceExists = false

  //console.log(workspaceList)
  const defaultOpt = document.createElement("option");
  defaultOpt.value = ""
  defaultOpt.textContent = "Please select a workspace";
  workspaceListselectBox.appendChild(defaultOpt);

  for (const w in workspaceList) {
    const opt = document.createElement("option");
    opt.value = workspaceList[w].id;
    opt.textContent = workspaceList[w].name;
    if (curWorkspaceId != "" && workspaceList[w].id == curWorkspaceId) {
      opt.setAttribute("selected", "selected");
      workspaceExists = true
    }
    workspaceListselectBox.appendChild(opt);
  }
}

// navbar에 있는 project select 에 project 목록 set
// 만약 curprojectid가 있으면 selected 하도록
// session에서 꺼내쓰려고 했으나 그냥 param으로 받는게 함.
export function setPrjSelectBox(projectList, curProjectId) {
  // function updatePrjSelectBox(workspaceId) {

  let projectListselectBox = document.getElementById("select-current-project");

  while (projectListselectBox.options.length > 0) {
    projectListselectBox.remove(0);
  }

  const defaultOpt = document.createElement("option");
  defaultOpt.value = ""
  defaultOpt.textContent = "Please select a project";
  projectListselectBox.appendChild(defaultOpt);

  const list = projectList || [];
  for (const p in list) {
    const opt = document.createElement("option");
    const row = list[p];
    opt.value = row.id;
    opt.textContent = row.name;
    const infraNs = row.nsid || row.NsId || "";
    if (infraNs) {
      opt.setAttribute("data-nsid", infraNs);
    }
    projectListselectBox.appendChild(opt);

    if (curProjectId != undefined && curProjectId != "" && row.id == curProjectId) {
      opt.setAttribute("selected", "selected");
    }
  }
}

// handle workspace

export async function createWorkspace(name, description, projects = null) {
  const controller = '/api/mc-iam-manager/CreateWorkspace'
  var requestData = {
    "name": name,
    "description": description
  };
  
  // projects가 제공된 경우 배열 형태로 추가
  if (projects && Array.isArray(projects) && projects.length > 0) {
    requestData.projects = projects.map(projectId => ({ "id": Number(projectId) }));
  }
  
  var data = {
    request: requestData
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data, null)
  try {
    return { success: true, message: response.data.responseData };
  } catch (error) {
    return { success: false, message: response.response.data.responseData };
  }
}

export async function getAllWorksaceList() {
  const controller = '/api/mc-iam-manager/listWorkspaces'
  const response = await webconsolejs["common/api/http"].commonAPIPost(controller, null, null)
  return response?.data?.responseData || []
}

export async function getWorkspaceById(wsId) {
  const controller = '/api/mc-iam-manager/getWorkspaceByID'
  var data = {
    pathParams: {
      workspaceId: wsId,
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data
  )
  return response.data.responseData
}

export async function updateWorkspaceById(wsId, desc) {
  const controller = '/api/mc-iam-manager/updateWorkspace'
  var data = {
    request: {
      description: desc,
    },
    pathParams: {
      workspaceId: wsId,
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data
  )
  return response.data.responseData
}

export async function deleteWorkspaceById(wsId) {
  const controller = '/api/mc-iam-manager/deleteWorkspace'
  var data = {
    pathParams: {
      "workspaceId": wsId.toString()
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data, null)
  return response.data.responseData
}

// handle project

export async function createProject(prjName, prjDesc) {
  const controller = '/api/mc-iam-manager/createProject'
  var data = {
    request: {
      "name": prjName,
      "description": prjDesc
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data, null)
  try {
    return { success: true, message: response.data.responseData };
  } catch (error) {
    return { success: false, message: response.response.data.responseData };
  }
}

export async function getProjectList() {
  const controller = '/api/mc-iam-manager/listProjects'
  const response = await webconsolejs["common/api/http"].commonAPIPost(controller, null, null)
  return response.data.responseData
}

// handle users

export async function getUsers() {
  const controller = '/api/mc-iam-manager/Listusers'
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    null,
    null
  )
  return response.data.responseData
}

export async function getUsersById(userId) {
  const controller = '/api/mc-iam-manager/getUserByID'
  var data = {
    pathParams: {
      userId: userId.toString(),
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data,
    null
  )
  return response?.data?.responseData || null
}

// handle roles
export async function createRole(roleName, roleDescription) {
  const controller = '/api/mc-iam-manager/CreateRole'
  var data = {
    request: {
      name: roleName,
      description: roleDescription
      // platformRole: "true"
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data,
    null
  )
  try {
    return { success: true, message: response.data.responseData };
  } catch (error) {
    return { success: false, message: response.response.data.responseData };
  }
}

export async function getRoleList() {
  const controller = '/api/mc-iam-manager/GetRoleList'
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    null,
    null
  )
  return response.data.responseData
}

export async function deleteRoleById(reqRoleId) {
  const controller = '/api/mc-iam-manager/DeleteRoleById'
  var data = {
    pathParams: {
      roleId: reqRoleId,
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data,
    null
  )
  try {
    return { success: true, message: response.data.responseData };
  } catch (error) {
    return { success: false, message: response.response.data.responseData };
  }
}

// handle permissions
export async function getPermissions() {
  const controller = '/api/mc-iam-manager/listMciamPermissions'
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    null,
    null
  )
  try {
    return { success: true, message: response.data.responseData };
  } catch (error) {
    return { success: false, message: response.response.data.responseData };
  }
}

export async function getdependentPermissionsByPolicyId(reqPolicyid) {
  const controller = '/api/mc-iam-manager/GetdependentPermissionsByPolicyId'
  var data = {
    pathParams: {
      policyid: reqPolicyid,
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data,
    null
  )
  try {
    return { success: true, message: response.data.responseData };
  } catch (error) {
    return { success: false, message: response.response.data.responseData };
  }
}

export async function appendResourcePermissionPolicesByOperationId(reqFramework, reqOperationid, reqDesc, reqRoleArr) {
  const controller = '/api/mc-iam-manager/AppendResourcePermissionPolicesByOperationId'
  var data = {
    pathParams: {
      framework: reqFramework,
      operationid: reqOperationid,
    },
    request: {
      desc: reqDesc,
      role: reqRoleArr,
    }
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data,
    null
  )
  try {
    return { success: true, message: response.data.responseData };
  } catch (error) {
    return { success: false, message: response.response.data.responseData };
  }
}

export async function deleteResourcePermissionPolicesByOperationId(reqFramework, reqOperationid, reqDesc, reqRoleArr) {
  const controller = '/api/mc-iam-manager/DeleteResourcePermissionPolicesByOperationId'
  var data = {
    pathParams: {
      framework: reqFramework,
      operationid: reqOperationid,
    },
    request: {
      desc: reqDesc,
      role: reqRoleArr,
    }
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data,
    null
  )
  try {
    return { success: true, message: response.data.responseData };
  } catch (error) {
    return { success: false, message: response.response.data.responseData };
  }
}

// handle workspace user role mapping

// replace: 그 워크스페이스에 이미 있는 다른 직접 배정 역할을 교체한다 (없으면 IAM 이 409 role_conflict)
export async function createWorkspaceUserRoleMappingByName(wsId, reqRoleID, UserID, { replace = false, ...options } = {}) {
  const controller = '/api/mc-iam-manager/assignWorkspaceRole'
  var data = {
    request: {
      workspaceId: String(wsId),
      roleId: String(reqRoleID),
      userId: String(UserID),
      ...(replace ? { replace: true } : {}),
    }
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data,
    null,
    options
  )
  return response.data.responseData
}

export async function getWorkspaceUserRoleMappingListOrderbyWorkspace(wsId) {
  const controller = '/api/mc-iam-manager/ListUsersAndRolesByWorkspaces'
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    null
  )
  return response.data.responseData
}

export async function getWorkspaceUserRoleMappingListByWorkspaceId(wsId) {
  const controller = '/api/mc-iam-manager/listUsersAndRolesByWorkspaces'
  var data = {
    pathParams: {
      workspaceId: wsId.toString(),
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data
  )
  return response.data.responseData
}

export async function removeWorkspaceUserRoleMapping(wsId, roleId, userId) {
  const controller = '/api/mc-iam-manager/removeWorkspaceRole'
  var data = {
    request: {
      workspaceId: String(wsId),
      roleId: String(roleId),
      userId: String(userId),
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data
  )
  return response.data.responseData
}

// handle workspace projects mapping

export async function createWPmapping(worskspaceId, projectsArr) {
  const controller = '/api/mc-iam-manager/createProject'
  var data = {
    request: {
      "workspaceId": worskspaceId,
      "projectIds": projectsArr
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data, null)
  try {
    return { success: true, message: response.data.responseData };
  } catch (error) {
    return { success: false, message: response.response.data.responseData };
  }
}

export async function updateWPmappings(wsId, projectsIdsArr) {
  const controller = '/api/mc-iam-manager/addProjectToWorkspace'
  var data = {
    request: {
      workspaceId: wsId.toString(),
      projectIds: projectsIdsArr,
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data
  )
  try {
    return { success: true, message: response.data.responseData };
  } catch (error) {
    return { success: false, message: response.response.data.responseData };
  }
}

export async function deleteWorkspaceProjectMappingById(wsId, projectsId) {
  const controller = '/api/mc-iam-manager/removeWorkspaceFromProject'
  const projectsIdsArr = (Array.isArray(projectsId) ? projectsId : [projectsId]).map(id => id.toString())
  var data = {
    request: {
      workspaceId: wsId.toString(),
      projectIds: projectsIdsArr
    }
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data
  )
  try {
    return { success: true, message: response.data.responseData };
  } catch (error) {
    return { success: false, message: response.response.data.responseData };
  }
}

export async function getWPmappingListByWorkspaceId(wsId) {
  const controller = '/api/mc-iam-manager/getWorkspaceProjectsByWorkspaceId'
  var data = {
    pathParams: {
      workspaceId: wsId.toString(),
    },
  };
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    data
  )
  return response.data.responseData
}

export async function getWPmappingListOrderbyWorkspace() {
  const controller = '/api/mc-iam-manager/listWorkspaceProjects'
  const response = await webconsolejs["common/api/http"].commonAPIPost(
    controller,
    null
  )
  return response.data.responseData
}


