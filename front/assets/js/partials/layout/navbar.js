// navigation 에 workspace목록, project목록 set
// - local storage에 저장된 user의 workspace목록, project 목록을 우선 set.
// - workspace 변경시 project 목록 조회
// - refresh 버튼 클릭 시 user의 workspace, project 목록 조회하여 local storage에 저장 init 호출
// - init은 저장된 user의 workspace목록, project 목록을 조회하여 set

let workspaceListselectBox = document.getElementById("select-current-workspace");
let projectListselectBox = document.getElementById("select-current-project");

let workspaceRefreshBtn = document.getElementById("refresh-user-ws-prj")// ws prj refresh 버튼

document.addEventListener('DOMContentLoaded', async function () {
    webconsolejs['common/cookie/authcookie'].syncSessionTokensFromCookies();
    webconsolejs['common/cookie/authcookie'].startProactiveTokenRefresh();
    await workspaceProjectInit() // workspace select box, project select box 초기화 from local storage
    if (workspaceListselectBox.value === ""){
        workspaceListselectBox.classList.add('is-invalid');
    }
    if (projectListselectBox.value === ""){
        projectListselectBox.classList.add('is-invalid');
    }
    // tooltip 추가
    var tooltipTriggerList = [].slice.call(document.querySelectorAll('[data-bs-toggle="tooltip"]'));
    var tooltipList = tooltipTriggerList.map(function (tooltipTriggerEl) {
        return new bootstrap.Tooltip(tooltipTriggerEl);
    });
});

// navbar에서는 변경시 session에만 set. 필요화면에서 사용
workspaceListselectBox.addEventListener('change', function () {
    if (this.value === ""){
        this.classList.add('is-invalid');
        return
    }else{
        this.classList.remove('is-invalid');
    }
    let workspace = { "Id": this.value, "Name": this.options[this.selectedIndex].text }
    webconsolejs["common/api/services/workspace_api"].setCurrentWorkspace(workspace);//세션에 저장
    setPrjSelectBox(workspace.Id)
});

projectListselectBox.addEventListener('change', function () {
    if (this.value === ""){
        this.classList.add('is-invalid');
        return
    }else{
        this.classList.remove('is-invalid');
    }
    const opt = this.options[this.selectedIndex];
    const nsFromAttr = opt ? (opt.getAttribute('data-nsid') || '') : '';
    let project = {
        "Id": this.value,
        "Name": opt ? opt.textContent : '',
        "NsId": nsFromAttr || (opt ? opt.textContent : '')
    };
    webconsolejs["common/api/services/workspace_api"].setCurrentProject(project);//세션에 저장
});

// refresh 버튼 클릭시 user의 workspace, project 목록을 다시 조회해 세션 캐시 갱신
workspaceRefreshBtn.addEventListener('click', async function () {
    webconsolejs["common/api/services/workspace_api"].setCurrentWorkspace("");
    webconsolejs["common/api/services/workspace_api"].setCurrentProject("");
    await workspaceProjectInit({ forceRefresh: true })
});

export async function setPrjSelectBox(workspaceId) {
    let projectList = await webconsolejs["common/api/services/workspace_api"].getProjectListByWorkspaceId(workspaceId)
    while (projectListselectBox.options.length > 0) {
        projectListselectBox.remove(0);
    }

    const defaultOpt = document.createElement("option");
    defaultOpt.value = ""
    defaultOpt.textContent = "Please select a project";
    projectListselectBox.appendChild(defaultOpt);

    let curProjectId = webconsolejs["common/api/services/workspace_api"].getCurrentProject()?.Id
    for (const p in projectList) {
        const opt = document.createElement("option");
        const row = projectList[p];
        opt.value = row.id;
        opt.textContent = row.name;
        const infraNs = row.nsid || row.NsId || "";
        if (infraNs) {
            opt.setAttribute("data-nsid", infraNs);
        }
        projectListselectBox.appendChild(opt);

        if (curProjectId != "" && row.id == curProjectId) {
            opt.setAttribute("selected", "selected");
        }
    }
}

// 기본은 local storage에 저장된 값 사용 -> 없으면 조회
// navbar에 workspace 목록 selectbox와 project 목록 select box set
// forceRefresh: true면 세션 캐시를 무시하고 목록을 다시 조회한다 (refresh 버튼 전용)
export async function workspaceProjectInit({ forceRefresh = false } = {}) {
    let userWorkspaceList = await webconsolejs["common/api/services/workspace_api"].getWorkspaceListByUser(forceRefresh);
    
    // workspace 목록이 비어있는 경우 처리
    if (!userWorkspaceList || !Array.isArray(userWorkspaceList) || userWorkspaceList.length === 0) {
        console.warn("No workspace data available");
        // 빈 selectbox 설정
        webconsolejs["common/api/services/workspace_api"].setWorkspaceSelectBox([], "");
        webconsolejs["common/api/services/workspace_api"].setPrjSelectBox(null, "");
        return { workspaceId: "", workspaceName: "", projectId: "", projectName: "", nsId: "" };
    }
    
    let curWorkspace = webconsolejs["common/api/services/workspace_api"].getCurrentWorkspace();
    let curWorkspaceId = "";
    let curWorkspaceName = "";
    if (curWorkspace) {
        curWorkspaceId = curWorkspace.Id;
        curWorkspaceName = curWorkspace.Name;
    }

    webconsolejs["common/api/services/workspace_api"].setWorkspaceSelectBox(userWorkspaceList, curWorkspaceId);

    let curProjectId = "";
    let curProjectName = "";
    let curNsId = "";
    if (curWorkspaceId == "" || curWorkspaceId == undefined) {
        webconsolejs["common/api/services/workspace_api"].setPrjSelectBox(null, "");
    } else {
        let userProjectList = await webconsolejs["common/api/services/workspace_api"].getUserProjectList(curWorkspaceId);
        let curProject = await webconsolejs["common/api/services/workspace_api"].getCurrentProject();
        if (curProject) {
            curProjectId = curProject.Id;
            curProjectName = curProject.Name;
            curNsId = curProject.NsId;
        }
        webconsolejs["common/api/services/workspace_api"].setPrjSelectBox(userProjectList, curProjectId);
        const prjSel = document.getElementById("select-current-project");
        if (prjSel && prjSel.value) {
            const opt = prjSel.options[prjSel.selectedIndex];
            const nsFromAttr = opt ? (opt.getAttribute('data-nsid') || '') : '';
            const synced = {
                Id: prjSel.value,
                Name: opt ? opt.textContent : '',
                NsId: nsFromAttr || (opt ? opt.textContent : '')
            };
            webconsolejs["common/api/services/workspace_api"].setCurrentProject(synced);
            curProjectId = synced.Id;
            curProjectName = synced.Name;
            curNsId = synced.NsId;
        } else if (curProjectId) {
            // 저장된 현재 project가 목록에 없으면(삭제·매핑 해제, 목록에서 제외한 system 등) 선택을 비운다
            webconsolejs["common/api/services/workspace_api"].setCurrentProject("");
            curProjectId = "";
            curProjectName = "";
            curNsId = "";
        }
    }

    return { workspaceId: curWorkspaceId, workspaceName: curWorkspaceName, projectId: curProjectId, projectName: curProjectName, nsId: curNsId };
}


document.getElementById("logoutbtn").addEventListener('click', async function () {
    webconsolejs['common/cookie/authcookie'].stopProactiveTokenRefresh();
    destroyAccessToken()
    sessionStorage.clear();
    window.location = "/auth/logout"
});

export function destroyAccessToken() {
    document.cookie = `Authorization=; path=/; expires=Thu, 01 Jan 1970 00:00:00 UTC;`;
}

// workspaceObj
// export async function setWorkspaceChanged(selectedWorkspaceValue){
//     console.log(" setWorkspaceChanged ")

//     if( selectedWorkspaceValue == ""){
//         console.log("selectedWorkspace Value empty")
//         return;
//     }

//     let projectListselectBox = document.getElementById("select-current-project");

//     let projectList = await webconsolejs["common/api/services/workspace_api"].getProjectListByWorkspaceId(selectedWorkspaceValue);
//     console.log("set project select box")
//     while (projectListselectBox.options.length > 0) {
//         projectListselectBox.remove(0);        
//     }

//     const defaultOpt = document.createElement("option");
//     defaultOpt.value = ""
//     defaultOpt.textContent = "Please select a project";
//     projectListselectBox.appendChild(defaultOpt);

//     let curProjectId = webconsolejs["common/api/services/workspace_api"].getCurrentProject()?.Id
//     for (const p in projectList) {
//         console.log("p ", p)
//         const opt = document.createElement("option");
//         opt.value = projectList[p].id;
//         opt.textContent = projectList[p].name;
//         projectListselectBox.appendChild(opt);

//         if (curProjectId != "" && projectList[p].id == curProjectId) {
//             opt.setAttribute("selected", "selected");
//         }
//     }
// }