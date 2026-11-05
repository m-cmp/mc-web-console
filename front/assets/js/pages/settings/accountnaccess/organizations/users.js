import { TabulatorFull as Tabulator } from "tabulator-tables";

// DOM 요소 캐싱
const DOM = {
  usersTable: document.getElementById('users-table'),
  viewModeCards: document.getElementById('view-mode-cards'),
  userInfoUsername: document.getElementById('user-info-username'),
  userInfoUsernameText: document.getElementById('user-info-username-text'),
  userInfoFirstname: document.getElementById('user-info-firstname'),
  userInfoLastname: document.getElementById('user-info-lastname'),
  userInfoEmail: document.getElementById('user-info-email'),
  userInfoEnabled: document.getElementById('user-info-enabled'),
  platformRolesList: document.getElementById('platform-roles-list'),
  workspaceRolesList: document.getElementById('workspace-roles-list'),
  cspRolesList: document.getElementById('csp-roles-list'),
  addUserModal: document.getElementById('add-user-modal'),
  addRoleMappingModal: document.getElementById('add-role-mapping-modal'),
  roleMappingType: document.getElementById('role-mapping-type'),
  roleMappingRole: document.getElementById('role-mapping-role'),
  roleMappingWorkspaceGroup: document.getElementById('role-mapping-workspace-group'),
  roleMappingWorkspace: document.getElementById('role-mapping-workspace')
};

// 중앙화된 상태 관리 객체
const AppState = {
  users: {
    list: [],
    selectedUser: null,
    workspaceRoles: [], // 선택된 사용자의 Workspace 카드 행 (워크스페이스, 역할)
    isLoading: false,
    error: null
  },
  
  ui: {
    viewMode: false,
    selectedRows: [],
    loadingStates: {
      users: false,
      userDetails: false,
      roleMapping: false
    }
  },
  
  tables: {
    usersTable: null
  }
};

// 선택된 행들을 관리하는 배열 (roles.js와 동일한 패턴)
var checked_array = [];

// HTML 이스케이프 (IAM 에서 받은 역할·그룹 이름을 innerHTML 로 그릴 때 사용)
function escapeHtml(value) {
  return String(value ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

// Platform Role 표시 — 직접 부여 역할 + 그룹(조직)에서 상속된 역할
// 목록 API(platform_roles)는 직접 부여 역할만 주므로, IAM effective-platform-roles 로 상속분까지 받아 표시한다.
const PlatformRoleResolver = {
  // 목록 응답의 직접 부여 역할
  directRoles(user) {
    if (!user) return [];
    return user.platform_roles || user.platformRoles || user.PlatformRoles || [];
  },

  // 화면에 표시할 역할: 유효 역할을 받았으면 그것, 아니면 직접 부여 역할
  displayRoles(user) {
    if (user && Array.isArray(user.effectivePlatformRoles)) return user.effectivePlatformRoles;
    return this.directRoles(user);
  },

  // effective-platform-roles 응답 → 화면용 역할 객체
  normalize(items) {
    return (Array.isArray(items) ? items : []).map(item => {
      const source = item.source || 'direct';
      const inherited = source.startsWith('group:');
      return {
        id: item.role_id,
        name: item.role_name,
        description: item.description,
        source,
        inherited,
        groupName: inherited ? source.slice('group:'.length) : ''
      };
    });
  },

  async fetch(userId) {
    const items = await webconsolejs["common/api/services/users_api"].getUserEffectivePlatformRoles(
      userId,
      { loaderType: 'none', silentErrors: true }
    );
    return this.normalize(items);
  },

  // 사용자 한 명의 유효 역할을 받아 user 객체와 목록 행에 반영. 실패하면 직접 부여 역할 표시를 유지한다.
  async load(user) {
    if (!user || user.id === undefined || user.id === null) return false;
    try {
      const roles = await this.fetch(user.id);
      user.effectivePlatformRoles = roles;
      this.reformatRow(user, roles);
      return true;
    } catch (error) {
      console.warn(`Failed to load effective platform roles for user ${user.id}:`, error);
      return false;
    }
  },

  reformatRow(user, roles) {
    const table = AppState.tables.usersTable;
    if (!table) return;
    const row = table.getRow(user.id);
    if (!row) return;
    row.getData().effectivePlatformRoles = roles;
    row.reformat();
  },

  // 목록 전체의 유효 역할을 배경에서 채운다 (동시 호출 수 제한)
  async loadForList(users, concurrency = 5) {
    const queue = [...(users || [])];
    const worker = async () => {
      while (queue.length > 0) {
        await this.load(queue.shift());
      }
    };
    const workers = Array.from({ length: Math.min(concurrency, queue.length) }, worker);
    await Promise.all(workers);
  }
};

// 선택된 사용자의 역할 카드 렌더링 (Platform 은 유효 역할 우선)
// Workspace 카드는 워크스페이스 이름을 그리는 updateWorkspaceInfo() 만 다룬다 (역할 이름으로 덮어쓰지 않도록)
function renderUserRoles(user) {
  UIManager.updateRoleRow('platform', PlatformRoleResolver.displayRoles(user));
  UIManager.updateRoleRow('csp', user.csp_roles || user.cspRoles || []);
}

// 선택된 사용자의 유효 Platform Role 을 다시 받아 카드에 반영
async function refreshSelectedUserPlatformRoles() {
  const user = AppState.users.selectedUser;
  if (!user) return;
  const loaded = await PlatformRoleResolver.load(user);
  if (loaded && AppState.users.selectedUser && AppState.users.selectedUser.id === user.id) {
    UIManager.updateRoleRow('platform', PlatformRoleResolver.displayRoles(AppState.users.selectedUser));
  }
}

// 공통 Toast 로 메시지 표시. type: 'success'(완료) | 'warning'(입력 확인) | 'error'(실패)
function notify(type, message) {
  const toast = webconsolejs["common/utils/toast"];
  if (toast && typeof toast.showToast === 'function') {
    toast.showToast(type, message);
  } else {
    console.warn(`[${type}] ${message}`);
  }
}

// 공통 확인 모달(#commonDefaultModal)을 Promise 로 감싼다. Confirm → true, Cancel·닫기 → false
// commonConfirmModal 은 Confirm 버튼에서 'module.func' 문자열을 eval 로 호출하므로, 이 모듈의 export(onCommonConfirm)로 돌려받는다.
const CONFIRM_MODAL_ID = 'commonDefaultModal';
let pendingConfirm = null; // { token, resolve }
let confirmSeq = 0;

function confirmCommon(title, content) {
  return new Promise((resolve) => {
    const modalEl = document.getElementById(CONFIRM_MODAL_ID);
    const modalApi = webconsolejs['partials/layout/modal'];
    if (!modalEl || !modalApi || typeof modalApi.commonConfirmModal !== 'function') {
      console.error('Common confirm modal is not available.');
      resolve(false);
      return;
    }
    if (pendingConfirm) pendingConfirm.resolve(false); // 이전 확인창이 남아 있으면 취소로 정리
    const token = String(++confirmSeq);
    let settled = false;
    const settle = (value) => {
      if (settled) return;
      settled = true;
      if (pendingConfirm && pendingConfirm.token === token) pendingConfirm = null;
      resolve(value);
    };
    pendingConfirm = { token, resolve: settle };
    // Confirm 버튼 onclick 이 먼저 실행되고(→ true), 그 뒤 닫힘 이벤트가 온다. Cancel·X·ESC 는 닫힘만 온다(→ false)
    modalEl.addEventListener('hidden.bs.modal', () => settle(false), { once: true });
    modalApi.commonConfirmModal(CONFIRM_MODAL_ID, title, content,
      'pages/settings/accountnaccess/organizations/users.onCommonConfirm', token);
  });
}

// 공통 확인 모달의 Confirm 버튼이 호출한다 (commonConfirmModal 의 func 인자)
export function onCommonConfirm(token) {
  if (pendingConfirm && pendingConfirm.token === String(token)) {
    pendingConfirm.resolve(true);
  }
}

// Bootstrap 모달을 닫고 닫힘 애니메이션이 끝날 때까지 기다린다 (모달 위에 모달을 겹쳐 띄우지 않기 위해)
function hideModalAndWait(modalEl) {
  return new Promise((resolve) => {
    const instance = modalEl && bootstrap.Modal.getInstance(modalEl);
    if (!instance || !modalEl.classList.contains('show')) {
      resolve();
      return;
    }
    modalEl.addEventListener('hidden.bs.modal', () => resolve(), { once: true });
    instance.hide();
  });
}

// 유틸리티 함수들
const Utils = {
  // 화면 메시지는 공통 Toast 로 표시 (type: success | warning | error)
  showAlert(message, type = 'warning') {
    notify(type, message);
  },
  
  formatDate(dateString) {
    if (!dateString) return '-';
    return new Date(dateString).toLocaleDateString();
  },
  
  formatStatus(enabled) {
    return enabled ? 
      '<span class="badge bg-success">Enabled</span>' : 
      '<span class="badge bg-danger">Disabled</span>';
  },
  
  formatRoles(roles) {
    if (!roles || roles.length === 0) return '-';
    return roles.map(role => role.name).join(', ');
  }
};

// 에러 핸들러
const ErrorHandler = {
  handle(error, context = '') {
    console.error(`Error in ${context}:`, error);
    notify('error', `Error: ${error.message}`);
  },
  
  wrapAsync(asyncFn, context) {
    return async (...args) => {
      try {
        return await asyncFn(...args);
      } catch (error) {
        this.handle(error, context);
        throw error;
      }
    };
  }
};

// 유저 관리 모듈
const UserManager = {
  // 유저 목록 로드
  async loadUsers() {
    try {
      const userList = await webconsolejs["common/api/services/users_api"].getUserList();
      return userList || [];
    } catch (error) {
      console.error("Error loading users:", error);
      throw error;
    }
  },

  // 유저 상세 정보 로드 (리스트 데이터에서 직접 추출)
  async loadUserDetails(userId) {
    try {
      // 리스트에서 해당 유저 정보 찾기
      const user = AppState.users.list.find(u => u.id === userId);
      if (!user) {
        throw new Error("User not found in list");
      }
      
      // 리스트 데이터를 그대로 반환 (API 호출 없음)
      return user;
    } catch (error) {
      console.error("Error loading user details:", error);
      throw error;
    }
  },

  // 폼 데이터 수집
  collectFormData() {
    const username = document.getElementById('create-user-username').value.trim();
    const email = document.getElementById('create-user-email').value.trim();
    // const password = document.getElementById('create-user-password').value;
    const data = {
      username,
      email,
      firstName: document.getElementById('create-user-firstname').value,
      lastName: document.getElementById('create-user-lastname').value,
      enabled: document.getElementById('create-user-enabled').checked,
      emailVerified: false // 고정값
    };
    // if (password && password.trim() !== '') {
    //   data.password = password.trim();
    // }
    return data;
  },

  // 유효성 검증
  validateUserData(userData) {
    const errors = [];

    const username = (userData.username || '').trim();
    const email = (userData.email || '').trim();

    if (!username) {
      errors.push('User ID is required');
    } else if (username.includes('@')) {
      errors.push('User ID must not be an email address');
    } else if (email && username === email) {
      errors.push('User ID must differ from email address');
    }

    if (!email) {
      errors.push('Email is required');
    } else if (!this.isValidEmail(email)) {
      errors.push('Invalid email format');
    }
    
    if (!userData.firstName || userData.firstName.trim() === '') {
      errors.push('First name is required');
    }
    
    if (!userData.lastName || userData.lastName.trim() === '') {
      errors.push('Last name is required');
    }

    // if (userData.password && userData.password.length < 8) {
    //   errors.push('Password must be at least 8 characters');
    // }

    return errors;
  },

  // 이메일 유효성 검증
  isValidEmail(email) {
    const emailRegex = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
    return emailRegex.test(email);
  },

  // 유저 생성
  async createUser(userData) {
    try {
      const response = await webconsolejs["common/api/services/users_api"].createUser(userData);
      return response;
    } catch (error) {
      console.error("Error creating user:", error);
      throw error;
    }
  },

  // 유저 수정
  async updateUser(userId, userData) {
    try {
      const response = await webconsolejs["common/api/services/users_api"].updateUser(userId, userData);
      return response;
    } catch (error) {
      console.error("Error updating user:", error);
      throw error;
    }
  },

  // 유저 삭제
  async deleteUser(userId) {
    try {
      const response = await webconsolejs["common/api/services/users_api"].deleteUser(userId);
      return response;
    } catch (error) {
      console.error("Error deleting user:", error);
      throw error;
    }
  },

  // 유저 역할 매핑 추가
  async addUserRole(userId, roleData) {
    try {
      const response = await webconsolejs["common/api/services/users_api"].addUserRole(userId, roleData);
      return response;
    } catch (error) {
      console.error("Error adding user role:", error);
      throw error;
    }
  }
};

// UI 관리 모듈
const UIManager = {
  // View 모드 표시
  showViewMode() {
    if (DOM.viewModeCards) {
      DOM.viewModeCards.classList.add('show');
    }
    AppState.ui.viewMode = true;
  },

  // View 모드 숨기기
  hideViewMode() {
    if (DOM.viewModeCards) {
      DOM.viewModeCards.classList.remove('show');
    }
    AppState.ui.viewMode = false;
  },

  // 모든 모드 숨기기
  hideAllModes() {
    this.hideViewMode();
  },

  // 유저 상세 정보 업데이트
  updateUserDetail(user) {
    if (!user) {
      this.clearUserDetail();
      return;
    }

    // API 응답 구조에 따라 필드명 조정
    const firstName = user.firstName || user.first_name || user.FirstName || "";
    const lastName = user.lastName || user.last_name || user.LastName || "";
    const email = user.email || user.Email || "";
    const enabled = user.enabled !== undefined ? user.enabled : 
                   user.Enabled !== undefined ? user.Enabled : 
                   user.status === 'active' || user.Status === 'active';

    // 기본 정보 업데이트
    if (DOM.userInfoFirstname) {
      DOM.userInfoFirstname.textContent = firstName;
    }
    if (DOM.userInfoLastname) {
      DOM.userInfoLastname.textContent = lastName;
    }
    if (DOM.userInfoEmail) {
      DOM.userInfoEmail.textContent = email;
    }
    if (DOM.userInfoEnabled) {
      DOM.userInfoEnabled.textContent = enabled ? 'Enabled' : 'Disabled';
    }

    // Enable/Disable 토글 버튼 업데이트
    const toggleBtn = document.getElementById('user-status-toggle-btn');
    if (toggleBtn) {
      toggleBtn.style.display = 'inline-block';
      if (enabled) {
        toggleBtn.textContent = 'Disable';
        toggleBtn.className = 'btn btn-sm btn-outline-danger';
      } else {
        toggleBtn.textContent = 'Enable';
        toggleBtn.className = 'btn btn-sm btn-outline-success';
      }
    }

    // User Info 제목에 유저 이름 표시
    if (DOM.userInfoUsername && DOM.userInfoUsernameText) {
      const fullName = `${firstName} ${lastName}`.trim();
      DOM.userInfoUsernameText.textContent = fullName || email;
      DOM.userInfoUsername.style.display = 'inline';
    }
  },

  // 유저 상세 정보 초기화
  clearUserDetail() {
    if (DOM.userInfoFirstname) DOM.userInfoFirstname.textContent = "";
    if (DOM.userInfoLastname) DOM.userInfoLastname.textContent = "";
    if (DOM.userInfoEmail) DOM.userInfoEmail.textContent = "";
    if (DOM.userInfoEnabled) DOM.userInfoEnabled.textContent = "";
    if (DOM.userInfoUsername) DOM.userInfoUsername.style.display = 'none';
    const toggleBtn = document.getElementById('user-status-toggle-btn');
    if (toggleBtn) toggleBtn.style.display = 'none';
    
    // 역할 목록 초기화
    this.clearRoleLists();
  },

  // 역할 목록 초기화
  clearRoleLists() {
    if (DOM.platformRolesList) DOM.platformRolesList.innerHTML = "";
    if (DOM.workspaceRolesList) DOM.workspaceRolesList.innerHTML = "";
    if (DOM.cspRolesList) DOM.cspRolesList.innerHTML = "";
  },

  // 역할 목록 업데이트 (테이블 그리드 형태)
  updateRoleLists(platformRoles = [], workspaceRoles = [], cspRoles = []) {
    // 모든 역할을 하나의 테이블로 통합
    const allRoles = [
      ...platformRoles.map(role => ({ ...role, type: 'Platform' })),
      ...workspaceRoles.map(role => ({ ...role, type: 'Workspace' })),
      ...cspRoles.map(role => ({ ...role, type: 'CSP' }))
    ];
    
    this.updateRoleTable(allRoles);
  },

  // 역할 테이블 업데이트 (HTML 템플릿 방식)
  updateRoleTable(roles) {
    // 역할을 타입별로 분류
    const platformRoles = roles.filter(role => role.type === 'Platform');
    const workspaceRoles = roles.filter(role => role.type === 'Workspace');
    const cspRoles = roles.filter(role => role.type === 'CSP');
    
    // Platform Roles 업데이트
    this.updateRoleRow('platform', platformRoles);
    
    // Workspace Roles 업데이트
    this.updateRoleRow('workspace', workspaceRoles);
    
    // CSP Roles 업데이트
    this.updateRoleRow('csp', cspRoles);
  },
  
  // 개별 역할 row 업데이트 (그리드 형태)
  updateRoleRow(roleType, roles) {
    const namesElement = document.getElementById(`${roleType}-roles-names`);
    const descriptionsElement = document.getElementById(`${roleType}-roles-descriptions`);
    const actionsElement = document.getElementById(`${roleType}-roles-actions`);
    
    if (!namesElement || !descriptionsElement || !actionsElement) {
      console.error(`Role elements not found for type: ${roleType}`);
      return;
    }
    
    if (roles.length === 0) {
      // 역할이 없을 때
      namesElement.innerHTML = '<span class="text-muted">-</span>';
      descriptionsElement.innerHTML = '<span class="text-muted">-</span>';
      actionsElement.innerHTML = `
        <div class="btn-list justify-content-center">
          <button class="btn btn-outline-primary btn-sm" onclick="openAddUserRoleModal('${roleType}')" title="Add ${roleType} role">
            <svg xmlns="http://www.w3.org/2000/svg" class="icon" width="16" height="16" viewBox="0 0 24 24" stroke-width="2" stroke="currentColor" fill="none" stroke-linecap="round" stroke-linejoin="round">
              <path stroke="none" d="M0 0h24v24H0z" fill="none"></path>
              <path d="M12 5l0 14"></path>
              <path d="M5 12l14 0"></path>
            </svg>
          </button>
        </div>
      `;
    } else {
      // 역할이 있을 때 - 그리드 형태에 맞게 스타일 조정
      // 그룹에서 상속된 역할은 출처 그룹과 함께 표시 (Groups 화면에서만 해제 가능)
      const roleNames = roles.map(role => role.inherited
        ? `<span class="badge bg-azure-lt me-1 mb-1" title="Inherited from group ${escapeHtml(role.groupName)}">${escapeHtml(role.name)} <span class="fw-normal">(via group ${escapeHtml(role.groupName)})</span></span>`
        : `<span class="badge bg-primary me-1 mb-1">${escapeHtml(role.name)}</span>`
      ).join('');
      namesElement.innerHTML = roleNames || '<span class="text-muted">-</span>';
      
      const roleDescriptions = roles.map(role => `<div class="text-muted small mb-1">${escapeHtml(role.description || 'No description')}</div>`).join('');
      descriptionsElement.innerHTML = roleDescriptions || '<span class="text-muted">-</span>';
      
      // Actions 컬럼 (삭제 버튼들 + 추가 버튼) — 삭제는 직접 부여 역할에만
      const removeButtons = roles.filter(role => !role.inherited).map(role => `
        <button class="btn btn-outline-danger btn-sm me-1" onclick="removeUserRole('${escapeHtml(role.id)}')" title="Remove ${escapeHtml(role.name)}">
          <svg xmlns="http://www.w3.org/2000/svg" class="icon" width="16" height="16" viewBox="0 0 24 24" stroke-width="2" stroke="currentColor" fill="none" stroke-linecap="round" stroke-linejoin="round">
            <path stroke="none" d="M0 0h24v24H0z" fill="none"></path>
            <path d="M4 7l16 0"></path>
            <path d="M10 11l0 6"></path>
            <path d="M14 11l0 6"></path>
            <path d="M5 7l1 12a2 2 0 0 0 2 2h8a2 2 0 0 0 2 -2l1 -12"></path>
            <path d="M9 7v-3a1 1 0 0 1 1 -1h4a1 1 0 0 1 1 1v3"></path>
          </svg>
        </button>
      `).join('');
      
      actionsElement.innerHTML = `
        <div class="btn-list justify-content-center">
          ${removeButtons}
          <button class="btn btn-outline-primary btn-sm" onclick="openAddUserRoleModal('${roleType}')" title="Add ${roleType} role">
            <svg xmlns="http://www.w3.org/2000/svg" class="icon" width="16" height="16" viewBox="0 0 24 24" stroke-width="2" stroke="currentColor" fill="none" stroke-linecap="round" stroke-linejoin="round">
              <path stroke="none" d="M0 0h24v24H0z" fill="none"></path>
              <path d="M12 5l0 14"></path>
              <path d="M5 12l14 0"></path>
            </svg>
          </button>
        </div>
      `;
    }
  },
  

};

// 테이블 관리 모듈
const TableManager = {
  // 유저 테이블 초기화
  async initUsersTable() {
    return new Promise((resolve, reject) => {

      // 테이블이 이미 존재하는 경우 제거
      if (AppState.tables.usersTable) {
        AppState.tables.usersTable.destroy();
      }

      // 테이블 요소 확인
      const tableElement = DOM.usersTable;
      if (!tableElement) {
        console.error("users-table element not found");
        reject(new Error("Table element not found"));
        return;
      }

      try {
        const table = new Tabulator("#users-table", {
          data: [],
          layout: "fitColumns",
          height: 400,
          pagination: true,
          paginationSize: 10,
          paginationSizeSelector: [10, 25, 50],
          reactiveData: true,
          columns: this.getUsersTableColumns()
        });

        // AppState에 테이블 인스턴스 저장
        AppState.tables.usersTable = table;

        // 테이블 초기화 완료 후 이벤트 리스너 설정
        table.on("tableBuilt", function () {
          resolve();
        });

        // 행 클릭 이벤트 추가 (체크박스 선택과 함께 동작)
        table.on("rowClick", function (e, row) {
          var userID = row.getCell("id").getValue();
          
          // 행 클릭 시 체크박스도 함께 선택/해제
          row.toggleSelect();
          
          // 선택된 행의 정보 표시
          getSelectedUserData(userID);
        });

        // 행 선택 변경 이벤트 추가 (roles.js와 동일한 패턴)
        table.on("rowSelectionChanged", function (data, rows) {
          checked_array = data;
        });

      } catch (error) {
        console.error("Error occurred while initializing table:", error);
        reject(error);
      }
    });
  },

  // 유저 테이블 컬럼 정의
  getUsersTableColumns() {
    return [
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
        title: "Id",
        field: "id",
        visible: false
      },
      {
        title: "Name",
        field: "name",
        sorter: "string",
        formatter: function(cell) {
          const user = cell.getRow().getData();
          // API 응답 구조에 따라 필드명 조정
          const firstName = user.firstName || user.first_name || user.FirstName || '';
          const lastName = user.lastName || user.last_name || user.LastName || '';
          const email = user.email || user.Email || '';
          return `${firstName} ${lastName}`.trim() || email;
        }
      },
      {
        title: "Email",
        field: "email",
        sorter: "string",
        formatter: function(cell) {
          const user = cell.getRow().getData();
          return user.email || user.Email || '';
        }
      },
      {
        title: "Status",
        field: "enabled",
        sorter: "boolean",
        formatter: function(cell) {
          const user = cell.getRow().getData();
          const enabled = user.enabled !== undefined ? user.enabled : 
                         user.Enabled !== undefined ? user.Enabled : 
                         user.status === 'active' || user.Status === 'active';
          return enabled ? 'Enabled' : 'Disabled';
        }
      },
      {
        title: "Platform Roles",
        field: "platformRoles",
        formatter: function(cell) {
          const user = cell.getRow().getData();
          const roles = PlatformRoleResolver.displayRoles(user);
          return roles.length > 0 ? 'Y' : 'N';
        }
      },
      {
        title: "Workspace Roles",
        field: "workspaceRoles",
        formatter: function(cell) {
          const user = cell.getRow().getData();
          const roles = user.workspaceRoles || user.workspace_roles || user.WorkspaceRoles || [];
          return roles.length > 0 ? 'Y' : 'N';
        }
      },
      {
        title: "CSP Roles",
        field: "cspRoles",
        formatter: function(cell) {
          const user = cell.getRow().getData();
          const roles = user.cspRoles || user.csp_roles || user.CSPRoles || [];
          return roles.length > 0 ? 'Y' : 'N';
        }
      }
    ];
  },

  // 테이블 데이터 설정
  setTableData(table, data) {
    if (table && data) {
      table.setData(data);
    }
  }
};

// 모달 관리 모듈
const ModalManager = {
  // 역할 타입 설정
  setRoleType(roleType) {
    if (DOM.roleMappingType) {
      DOM.roleMappingType.value = roleType;
      this.loadRolesByType(roleType);
      this.updateWorkspaceField(roleType);
    }
  },

  // Workspace Role 일 때만 Workspace 선택을 보이고 목록을 채운다 (헤더의 현재 워크스페이스를 기본 선택)
  async updateWorkspaceField(roleType) {
    if (!DOM.roleMappingWorkspaceGroup || !DOM.roleMappingWorkspace) return;
    const isWorkspace = roleType === 'workspace';
    DOM.roleMappingWorkspaceGroup.classList.toggle('d-none', !isWorkspace);
    DOM.roleMappingWorkspace.required = isWorkspace;
    if (!isWorkspace) {
      DOM.roleMappingWorkspace.value = '';
      return;
    }
    const workspaceApi = webconsolejs['common/api/services/workspace_api'];
    try {
      const workspaces = await workspaceApi.getAllWorksaceList();
      const current = workspaceApi.getCurrentWorkspace?.();
      const currentId = current?.Id ?? current?.id;
      DOM.roleMappingWorkspace.innerHTML = '<option value="">Select workspace</option>';
      (Array.isArray(workspaces) ? workspaces : []).forEach((ws) => {
        const id = ws.id ?? ws.ID;
        if (id === undefined || id === null) return;
        const option = document.createElement('option');
        option.value = String(id);
        option.textContent = ws.name ?? String(id);
        DOM.roleMappingWorkspace.appendChild(option);
      });
      if (currentId !== undefined && currentId !== null &&
          DOM.roleMappingWorkspace.querySelector(`option[value="${CSS.escape(String(currentId))}"]`)) {
        DOM.roleMappingWorkspace.value = String(currentId);
      }
    } catch (error) {
      console.error('Failed to load workspace list:', error);
      notify('error', 'Failed to load workspace list.');
    }
  },

  // 역할 타입별 역할 목록 로드
  async loadRolesByType(roleType) {
    try {
      if (!webconsolejs['common/api/services/roles_api']) {
        console.error('roles_api service not found');
        return;
      }

      const allRoles = await webconsolejs['common/api/services/roles_api'].getRoleList();
      const roles = this.filterRolesByType(allRoles || [], roleType);
      this.populateRoleSelect(roles);
    } catch (error) {
      console.error('Failed to load role list:', error);
    }
  },

  getRoleTypes(role) {
    if (Array.isArray(role.role_types) && role.role_types.length > 0) {
      return role.role_types;
    }
    if (Array.isArray(role.roleTypes) && role.roleTypes.length > 0) {
      return role.roleTypes;
    }

    const roleSubs = role.role_subs || role.roleSubs || [];
    return roleSubs
      .map((sub) => sub.role_type || sub.roleType)
      .filter(Boolean);
  },

  filterRolesByType(roles, roleType) {
    if (!roleType) {
      return roles;
    }

    const normalizedType = roleType.toLowerCase();
    return roles.filter((role) => {
      const roleTypes = this.getRoleTypes(role);
      return roleTypes.some((type) => String(type).toLowerCase() === normalizedType);
    });
  },

  // 역할 선택 드롭다운 채우기
  populateRoleSelect(roles) {
    if (!DOM.roleMappingRole) return;

    DOM.roleMappingRole.innerHTML = '<option value="">Select role</option>';
    roles.forEach((role) => {
      const roleId = role.id ?? role.roleId ?? role.ID;
      const roleName = role.name ?? role.roleName ?? '';
      if (!roleId) {
        return;
      }

      const option = document.createElement('option');
      option.value = roleId;
      option.textContent = roleName;
      DOM.roleMappingRole.appendChild(option);
    });
  }
};

// 전역 함수들
window.setRoleType = function(roleType) {
  ModalManager.setRoleType(roleType);
};

// 새로운 User 생성 관련 함수들 (MCI 패턴과 동일하게)
window.addNewUser = function() {
  // MCI 패턴과 동일하게 단순히 초기화만 수행
  // 실제 폼 초기화는 DOMContentLoaded에서 처리
};

window.goBackToUserList = function() {
  window.location.hash = "#index";
};

window.deployUser = async function() {
  
  // 폼 데이터 수집 및 검증
  const formData = UserManager.collectFormData();
  const errors = UserManager.validateUserData(formData);
  
  if (errors.length > 0) {
    notify('warning', 'Validation errors: ' + errors.join(', '));
    return;
  }
  try {
    const response = await UserManager.createUser(formData);
    
    notify('success', "User created successfully!");
    
    // User 목록으로 돌아가기
    window.location.hash = "#index";
    
    // User 목록 새로고침
    await initUsers();
    
  } catch (error) {
    console.error('User creation error:', error);
    notify('error', 'Failed to create user: ' + error.message);
  }
};

window.createUser = async function() {
  const formData = {
    firstName: document.getElementById('add-user-firstname').value,
    lastName: document.getElementById('add-user-lastname').value,
    email: document.getElementById('add-user-email').value,
    // password: document.getElementById('add-user-password').value,
    enabled: document.getElementById('add-user-enabled').checked
  };

  try {
    await UserManager.createUser(formData);
    
    // 모달 닫기
    const modal = bootstrap.Modal.getInstance(DOM.addUserModal);
    if (modal) modal.hide();
    
    // 폼 초기화
    document.getElementById('add-user-form').reset();
    
    // 유저 목록 새로고침
    await initUsers();
    
  } catch (error) {
    console.error('Error creating user:', error);
  }
};

window.submitUserRoleMapping = async function() {
  if (!AppState.users.selectedUser) {
    notify('warning', 'Please select a user.');
    return;
  }

  const roleType = DOM.roleMappingType.value;
  const roleId = DOM.roleMappingRole.value;
  const roleName = DOM.roleMappingRole.selectedOptions?.[0]?.textContent || String(roleId);

  if (!roleType || !roleId) {
    notify('warning', 'Please select role type and role.');
    return;
  }

  // Workspace Role 은 모달에서 고른 워크스페이스에 부여한다 (헤더 워크스페이스·기본값 '1' 사용 안 함)
  let workspaceId = '';
  let workspaceName = '';
  let previousRoles = [];
  if (roleType === 'workspace') {
    workspaceId = DOM.roleMappingWorkspace?.value || '';
    workspaceName = DOM.roleMappingWorkspace?.selectedOptions?.[0]?.textContent || workspaceId;
    if (!workspaceId) {
      notify('warning', 'Please select a workspace.');
      return;
    }
    // 한 워크스페이스에 역할은 하나 — 이미 있으면 교체할지 묻는다 (Workspace 카드에 불러 둔 행 기준)
    const inWorkspace = AppState.users.workspaceRoles.filter((r) => String(r.workspaceId) === String(workspaceId));
    if (inWorkspace.some((r) => String(r.roleId) === String(roleId))) {
      notify('warning', `User already has role "${roleName}" in workspace "${workspaceName}".`);
      return;
    }
    previousRoles = inWorkspace;
    if (previousRoles.length > 0) {
      const names = previousRoles.map((r) => `"${r.roleName}"`).join(', ');
      // 모달을 겹치지 않도록 Add Role 모달을 닫고(입력값은 유지) 공통 확인 모달을 띄운다
      await hideModalAndWait(DOM.addRoleMappingModal);
      const ok = await confirmCommon('Replace Workspace Role',
        `User already has role ${names} in workspace "${workspaceName}". Replace it with "${roleName}"?`);
      if (!ok) {
        // 취소: 아무 요청도 보내지 않고, 고른 값 그대로 Add Role 모달로 돌아간다
        bootstrap.Modal.getOrCreateInstance(DOM.addRoleMappingModal).show();
        return;
      }
    }
  }

  const selectedUserId = AppState.users.selectedUser.id;
  try {
    // 새 역할을 먼저 부여한다 — 부여가 실패하면 기존 역할이 그대로 남아 사용자가 역할 없이 남지 않는다
    await UserManager.addUserRole(selectedUserId, {
      roleType: roleType,
      roleId: roleId,
      workspaceId: workspaceId
    });
  } catch (error) {
    console.error('Error adding role:', error);
    notify('error', 'Failed to add role: ' + (error.message || 'Unknown error'));
    return;
  }

  const modal = bootstrap.Modal.getInstance(DOM.addRoleMappingModal);
  if (modal) modal.hide();
  document.getElementById('add-role-mapping-form').reset();
  ModalManager.updateWorkspaceField('');

  let replaceFailed = false;
  if (roleType === 'workspace' && previousRoles.length > 0) {
    // 교체: 부여 후 다시 조회해 이전 역할이 아직 남아 있을 때만 제거한다.
    // IAM 이 같은 워크스페이스 재부여를 "갱신"으로 처리하면 이전 역할은 이미 없으므로 제거 요청을 보내지 않는다.
    try {
      const usersApi = webconsolejs["common/api/services/users_api"];
      const pairs = await usersApi.getUserWorkspaceRolesByUserID(selectedUserId);
      const remaining = new Set((Array.isArray(pairs) ? pairs : [])
        .filter((p) => String(p.workspace_id) === String(workspaceId))
        .map((p) => String(p.role_id)));
      for (const prev of previousRoles) {
        if (String(prev.roleId) !== String(roleId) && remaining.has(String(prev.roleId))) {
          await usersApi.removeUserWorkspaceRole(selectedUserId, workspaceId, prev.roleId);
        }
      }
    } catch (error) {
      console.error('Error removing previous workspace role:', error);
      replaceFailed = true;
      notify('error', `Role "${roleName}" was added, but the previous role in workspace "${workspaceName}" could not be removed.`);
    }
  }

  if (!replaceFailed) {
    notify('success', previousRoles.length > 0
      ? `Role in workspace "${workspaceName}" replaced with "${roleName}".`
      : 'Role added successfully.');
  }

  try {
    const userList = await UserManager.loadUsers();
    AppState.users.list = userList || [];
    const updatedUser = AppState.users.list.find((user) => user.id === selectedUserId);
    if (updatedUser && AppState.users.selectedUser && AppState.users.selectedUser.id === selectedUserId) {
      AppState.users.selectedUser = updatedUser;
      renderUserRoles(updatedUser);
      if (roleType === 'platform') {
        await refreshSelectedUserPlatformRoles();
      }
    }
    if (roleType === 'workspace') {
      await loadWorkspaceRoleCard(selectedUserId);
    }
  } catch (error) {
    console.error('Failed to refresh user roles:', error);
  }
};

window.openAddUserRoleModal = async function(roleType) {
  if (!AppState.users.selectedUser) {
    notify('warning', 'Please select a user.');
    return;
  }

  setRoleType(roleType);

  let modal = bootstrap.Modal.getInstance(DOM.addRoleMappingModal);
  if (!modal) {
    modal = new bootstrap.Modal(DOM.addRoleMappingModal);
  }
  modal.show();
};

window.removeUserRole = async function(roleId) {
  if (!AppState.users.selectedUser) {
    notify('warning', 'Please select a user.');
    return;
  }

  const platformRole = PlatformRoleResolver.displayRoles(AppState.users.selectedUser).find((r) => String(r.id) === String(roleId));
  const platformLabel = platformRole ? `platform role "${platformRole.name}"` : 'this platform role';
  if (await confirmCommon('Remove Platform Role', `Are you sure you want to remove ${platformLabel}?`)) {
    try {
      await webconsolejs["common/api/services/users_api"].removeUserRole(
        AppState.users.selectedUser.id, 
        roleId
      );
      
      notify('success', 'Role removed successfully.');
      
      // 유저 상세 정보 새로고침 (목록을 다시 받아 직접 부여 역할 갱신 후 유효 역할 재조회)
      const selectedUserId = AppState.users.selectedUser.id;
      AppState.users.list = (await UserManager.loadUsers()) || [];
      const userDetails = AppState.users.list.find((user) => user.id === selectedUserId);
      if (userDetails) {
        AppState.users.selectedUser = userDetails;
        renderUserRoles(userDetails);
        await refreshSelectedUserPlatformRoles();
      }
      
    } catch (error) {
      console.error('Error removing role:', error);
    }
  }
};

// Workspace 역할 제거 — 해당 워크스페이스의 (사용자, 역할) 매핑 하나만 제거
window.removeUserWorkspaceRole = async function(workspaceId, roleId) {
  if (!AppState.users.selectedUser) {
    notify('warning', 'Please select a user.');
    return;
  }
  const userId = AppState.users.selectedUser.id;
  const entry = AppState.users.workspaceRoles.find(
    (r) => String(r.workspaceId) === String(workspaceId) && String(r.roleId) === String(roleId)
  );
  const label = entry ? `role "${entry.roleName}" in workspace "${entry.workspaceName}"` : 'this workspace role';

  if (!(await confirmCommon('Remove Workspace Role', `Are you sure you want to remove ${label}?`))) return;

  try {
    await webconsolejs["common/api/services/users_api"].removeUserWorkspaceRole(userId, workspaceId, roleId);
    notify('success', 'Workspace role removed successfully.');
    // Workspace 카드만 갱신 (Platform 카드는 건드리지 않는다)
    await loadWorkspaceRoleCard(userId);
  } catch (error) {
    console.error('Error removing workspace role:', error);
    notify('error', 'Failed to remove workspace role: ' + (error.message || 'Unknown error'));
  }
};

// 사용자 활성화/비활성화 토글
window.toggleUserStatus = async function() {
  const user = AppState.users.selectedUser;
  if (!user) {
    notify('warning', 'Please select a user.');
    return;
  }

  const enabled = user.enabled !== undefined ? user.enabled :
                  user.Enabled !== undefined ? user.Enabled :
                  user.status === 'active' || user.Status === 'active';

  if (enabled) {
    notify('warning', 'Disable is not yet supported.');
    return;
  }

  if (!(await confirmCommon('Enable User', `Enable user "${user.userName || user.username || user.id}"?`))) {
    return;
  }

  try {
    const response = await webconsolejs["common/api/services/users_api"].updateUserStatus(user.id, 'approved');
    if (response && (response.status === 204 || response.status === 200)) {
      notify('success', 'User enabled successfully.');
      await initUsers();
    } else {
      notify('error', 'Failed to enable user.');
    }
  } catch (error) {
    console.error('Error toggling user status:', error);
    notify('error', 'An error occurred: ' + error.message);
  }
};

// =============================================================================
// Export Functions (webconsolejs에 자동 등록되는 함수들)
// =============================================================================

// HTML: onclick="webconsolejs['partials/layout/modal'].commonModal(..., 'pages/settings/accountnaccess/organizations/users.deleteUser')"
// Modal Confirm 버튼 클릭 시 실행됨
export function deleteUser() {
  if (!AppState.users.selectedUser) {
    webconsolejs["common/utils/toast"].showToast(
      webconsolejs["common/utils/toast"].TOAST_TYPES.WARNING,
      'No user selected for deletion.'
    );
    return;
  }

  executeWithToast(
    () => webconsolejs["common/api/services/users_api"].deleteUser(AppState.users.selectedUser.id),
    "User deleted successfully",
    "User deletion failed"
  ).then(() => {
    UIManager.hideViewMode();
    initUsers();
  });
}

function executeWithToast(apiCall, successMessage, errorMessage) {
  webconsolejs["common/utils/toast"].showProgressToast("API", "processing");

  return apiCall()
    .then(response => {
      webconsolejs["common/utils/toast"].hideProgressToast();
      webconsolejs["common/utils/toast"].showToast(
        webconsolejs["common/utils/toast"].TOAST_TYPES.SUCCESS,
        successMessage
      );
      return response;
    })
    .catch(error => {
      webconsolejs["common/utils/toast"].hideProgressToast();
      webconsolejs["common/utils/toast"].showToast(
        webconsolejs["common/utils/toast"].TOAST_TYPES.ERROR,
        errorMessage
      );
      throw error;
    });
}

// =============================================================================
// Window Global Functions (window 객체에 직접 등록되는 함수들)
// =============================================================================

// 선택된 유저들 삭제 (roles.js의 deleteRole과 동일한 패턴)
window.deleteUsers = async function() {
  
  if (checked_array.length === 0) {
    notify('warning', "Please select users to delete.");
    return;
  }

  if (await confirmCommon('Delete Users', `Are you sure you want to delete ${checked_array.length} selected users?`)) {
    try {
      // 선택된 모든 유저 삭제
      for (const user of checked_array) {
        await UserManager.deleteUser(user.id);
      }
      
      notify('success', "Selected users deleted successfully.");
      
      // 유저 목록 새로고침
      await initUsers();
      
    } catch (error) {
      console.error('Error deleting users:', error);
      notify('error', 'An error occurred while deleting users: ' + error.message);
    }
  }
};

// 클릭한 유저 정보 가져오기 (리스트 데이터에서 직접 추출)
async function getSelectedUserData(userID) {
  
  try {
    // 리스트에서 해당 유저 정보 찾기
    const user = AppState.users.list.find(u => u.id === userID);
    if (!user) {
      console.error("User not found in list");
      return;
    }
    // 선택된 유저 정보 설정
    setUserInfoData(user);
    
    // View Mode 활성화
    UIManager.showViewMode();
    UIManager.updateUserDetail(user);
    
    // 유저의 역할 정보 로드 — Platform 은 그룹 상속분 포함 유효 역할로 다시 그린다
    renderUserRoles(user);
    refreshSelectedUserPlatformRoles();
    
    // Workspace 카드 로드 (워크스페이스별 역할) — 응답 전까지 이전 사용자 값이 남지 않도록 비운다
    updateWorkspaceInfo([]);
    await loadWorkspaceRoleCard(userID);
    // 그룹 정보 로드
    try {
      await loadUserGroups(userID);
    } catch (groupError) {
      console.error("Failed to load group information:", groupError);
    }
  } catch (error) {
    console.error("Failed to load user information:", error);
  }
}

// 클릭한 유저의 info값 세팅 (roles.js의 setRoleInfoData와 동일한 패턴)
function setUserInfoData(userData) {
  try {
    // 선택된 유저를 AppState에 저장
    AppState.users.selectedUser = userData;
  } catch (e) {
    console.error(e);
  }
}

// Workspace 카드 데이터 로드: (워크스페이스, 역할) 쌍 + 워크스페이스 설명
// 쌍은 IAM getUserWorkspaceAndWorkspaceRolesByUserID 한 번으로 받고, 설명은 사용자 워크스페이스 목록에서 붙인다.
async function loadWorkspaceRoleCard(userId) {
  const usersApi = webconsolejs["common/api/services/users_api"];
  try {
    const [pairs, workspaces] = await Promise.all([
      usersApi.getUserWorkspaceRolesByUserID(userId),
      usersApi.getUserWorkspacesByUserID(userId).catch((error) => {
        console.warn('Failed to load workspace descriptions:', error);
        return [];
      })
    ]);
    // 응답이 오는 동안 다른 사용자를 선택했으면 그리지 않는다
    if (!AppState.users.selectedUser || String(AppState.users.selectedUser.id) !== String(userId)) return;

    const descriptions = new Map((Array.isArray(workspaces) ? workspaces : []).map((ws) => [String(ws.id), ws.description || '']));
    // IAM 은 사용자가 한 워크스페이스에 역할이 여러 개면 같은 쌍을 중복해서 돌려준다 → (워크스페이스, 역할) 기준으로 한 번만
    const seen = new Set();
    const uniquePairs = (Array.isArray(pairs) ? pairs : []).filter((item) => {
      const key = `${item.workspace_id}:${item.role_id}`;
      if (seen.has(key)) return false;
      seen.add(key);
      return true;
    });
    const rows = uniquePairs.map((item) => ({
      workspaceId: item.workspace_id,
      workspaceName: item.workspace_name || String(item.workspace_id),
      roleId: item.role_id,
      roleName: item.role_name || String(item.role_id),
      description: descriptions.get(String(item.workspace_id)) || ''
    })).sort((a, b) => a.workspaceName.localeCompare(b.workspaceName) || a.roleName.localeCompare(b.roleName));
    updateWorkspaceInfo(rows);
  } catch (error) {
    console.error('Failed to load workspace roles:', error);
    if (AppState.users.selectedUser && String(AppState.users.selectedUser.id) === String(userId)) {
      updateWorkspaceInfo([]);
    }
  }
}

// Workspace 카드 렌더링 — 한 줄(<tr>) = (워크스페이스, 역할) 하나. Name / Description / Actions 세 칸이 한 행에 묶여
// 긴 이름이 줄바꿈돼도 줄이 어긋나지 않는다. Add 버튼은 tfoot 의 #workspace-roles-actions 에 고정.
function updateWorkspaceInfo(rows) {
  const tbody = document.getElementById('workspace-roles-rows');
  if (!tbody) {
    console.error("Workspace role elements not found");
    return;
  }

  AppState.users.workspaceRoles = Array.isArray(rows) ? rows : [];

  if (AppState.users.workspaceRoles.length === 0) {
    tbody.innerHTML = `
      <tr>
        <td class="ps-0"><span class="text-muted">-</span></td>
        <td><span class="text-muted">-</span></td>
        <td></td>
      </tr>`;
    return;
  }

  const wrap = 'style="overflow-wrap: anywhere; word-break: break-word;"';
  tbody.innerHTML = AppState.users.workspaceRoles.map((r) => `
    <tr class="workspace-role-row" data-key="${escapeHtml(`${r.workspaceId}:${r.roleId}`)}">
      <td class="ps-0" ${wrap}>
        <span class="workspace-role-workspace me-1" title="${escapeHtml(r.workspaceName)}">${escapeHtml(r.workspaceName)}</span>
        <span class="workspace-role-role badge bg-blue-lt" ${wrap}>${escapeHtml(r.roleName)}</span>
      </td>
      <td class="workspace-role-description text-muted small" ${wrap}>${escapeHtml(r.description || 'No description')}</td>
      <td class="text-center pe-0">
        <button class="btn btn-outline-danger btn-sm" onclick="removeUserWorkspaceRole('${escapeHtml(r.workspaceId)}', '${escapeHtml(r.roleId)}')" title="Remove ${escapeHtml(r.roleName)} in ${escapeHtml(r.workspaceName)}">
          <svg xmlns="http://www.w3.org/2000/svg" class="icon" width="16" height="16" viewBox="0 0 24 24" stroke-width="2" stroke="currentColor" fill="none" stroke-linecap="round" stroke-linejoin="round">
            <path stroke="none" d="M0 0h24v24H0z" fill="none"></path>
            <path d="M4 7l16 0"></path>
            <path d="M10 11l0 6"></path>
            <path d="M14 11l0 6"></path>
            <path d="M5 7l1 12a2 2 0 0 0 2 2h8a2 2 0 0 0 2 -2l1 -12"></path>
            <path d="M9 7v-3a1 1 0 0 1 1 -1h4a1 1 0 0 1 1 1v3"></path>
          </svg>
        </button>
      </td>
    </tr>`).join('');
}

// 이벤트 리스너 설정
function setupEventListeners() {
  // 역할 타입 변경 이벤트
  if (DOM.roleMappingType) {
    DOM.roleMappingType.addEventListener('change', function() {
      ModalManager.loadRolesByType(this.value);
      ModalManager.updateWorkspaceField(this.value);
    });
  }
}

// 초기화 함수
async function initUsers() {
  try {
    // 0. 뷰 상태 초기화 (패널/선택 상태 리셋)
    UIManager.hideViewMode();
    AppState.users.selectedUser = null;

    // 1. 테이블 초기화
    await TableManager.initUsersTable();

    // 2. 유저 목록 가져오기
    const userList = await UserManager.loadUsers();

    // 3. 테이블에 데이터 설정
    if (userList && userList.length > 0) {
      AppState.users.list = userList;
      TableManager.setTableData(AppState.tables.usersTable, userList);
      // 목록 Platform Roles 열: 그룹 상속 역할 반영 (배경 로드)
      PlatformRoleResolver.loadForList(userList);
    } else {
      // 데이터가 없는 경우 빈 배열로 설정
      AppState.users.list = [];
      TableManager.setTableData(AppState.tables.usersTable, []);
    }

    // 4. 이벤트 리스너 설정
    setupEventListeners();

  } catch (error) {
    console.error("Error in initUsers:", error);
  }
}

// MCI 패턴과 동일하게 webconsolejs 등록 없이 전역 함수만 사용

// 전역 함수: 사용자 생성 (모달용)
async function createUser() {
  try {
    const userData = UserManager.collectFormData();
    const errors = UserManager.validateUserData(userData);
    
    if (errors.length > 0) {
      notify('warning', 'Validation errors: ' + errors.join(', '));
      return;
    }
    
    const response = await UserManager.createUser(userData);
    
    if (response.status === 200 || response.status === 201) {
      notify('success', 'User created successfully');
      // 모달 닫기
      const modal = bootstrap.Modal.getInstance(document.getElementById('add-user-modal'));
      if (modal) {
        modal.hide();
      }
      // 사용자 목록 새로고침
      await initUsers();
    } else {
      notify('error', 'Failed to create user: ' + (response.data?.message || 'Unknown error'));
    }
  } catch (error) {
    console.error('Error creating user:', error);
    notify('error', 'Error creating user: ' + error.message);
  }
}

// 전역 함수: 사용자 배포 (폼용)
async function deployUser() {
  try {
    const userData = UserManager.collectFormData();
    const errors = UserManager.validateUserData(userData);
    
    if (errors.length > 0) {
      notify('warning', 'Validation errors: ' + errors.join(', '));
      return;
    }
    
    const response = await UserManager.createUser(userData);
    
    if (response.status === 200 || response.status === 201) {
      notify('success', 'User created successfully');
      // 사용자 목록으로 돌아가기
      goBackToUserList();
      // 사용자 목록 새로고침
      await initUsers();
    } else {
      notify('error', 'Failed to create user: ' + (response.data?.message || 'Unknown error'));
    }
  } catch (error) {
    console.error('Error creating user:', error);
    notify('error', 'Error creating user: ' + error.message);
  }
}

// 전역 함수: 사용자 목록으로 돌아가기
function goBackToUserList() {
  // usercreate 섹션 숨기기
  const createSection = document.getElementById('usercreate');
  if (createSection) {
    createSection.style.display = 'none';
  }
  
  // index 섹션 보이기
  const indexSection = document.getElementById('index');
  if (indexSection) {
    indexSection.style.display = 'block';
  }
}

// 비밀번호 재설정 모달 열기
window.openResetPasswordModal = function() {
  if (!AppState.users.selectedUser) {
    notify('warning', 'Please select a user.');
    return;
  }
  const modal = bootstrap.Modal.getOrCreateInstance(document.getElementById('reset-password-modal'));
  modal.show();
};

// 비밀번호 재설정 실행
window.resetUserPassword = async function() {
  if (!AppState.users.selectedUser) {
    notify('warning', 'Please select a user.');
    return;
  }

  const newPassword = document.getElementById('reset-password-new').value;
  const confirmPassword = document.getElementById('reset-password-confirm').value;

  if (!newPassword || newPassword.trim() === '') {
    notify('warning', 'Please enter a new password.');
    return;
  }

  if (newPassword.length < 8) {
    notify('warning', 'Password must be at least 8 characters.');
    return;
  }

  if (newPassword !== confirmPassword) {
    notify('warning', 'Passwords do not match.');
    return;
  }

  try {
    const response = await webconsolejs["common/api/services/users_api"].resetUserPassword(
      AppState.users.selectedUser.id,
      newPassword
    );

    if (response && (response.status === 200 || response.status === 204 || response.data?.success)) {
      notify('success', 'Password reset successfully.');
      const modal = bootstrap.Modal.getInstance(document.getElementById('reset-password-modal'));
      if (modal) modal.hide();
      document.getElementById('reset-password-form').reset();
    } else {
      notify('error', 'Failed to reset password: ' + (response?.data?.message || 'Unknown error'));
    }
  } catch (error) {
    console.error('Error resetting password:', error);
    notify('error', 'Error resetting password: ' + error.message);
  }
};

// DOMContentLoaded 이벤트 리스너 등록
document.addEventListener("DOMContentLoaded", async function () {
  
  try {
    // 페이지 헤더에 Add User 버튼 추가 (MCI 패턴과 동일하게)
    if (typeof webconsolejs !== 'undefined' && webconsolejs['partials/layout/navigatePages']) {
      webconsolejs['partials/layout/navigatePages'].addPageHeaderButton(
        "usercreate", // targetSection - usercreate 섹션으로 이동
        "Add User" // createBtnName
      );
    }
    
    await initUsers();
  } catch (error) {
    console.error("Error occurred during initialization:", error);
  }
});

// ===== 그룹(Organization) 관련 함수 =====

// 사용자의 소속 그룹 목록 로드 및 렌더링
async function loadUserGroups(userId) {
    try {
        const groups = await webconsolejs["common/api/services/groups_api"].getUserGroups(userId);
        renderUserGroupsList(groups || []);
    } catch (error) {
        console.error("Error loading user groups:", error);
        renderUserGroupsList([]);
    }
}

// 사용자 그룹 목록 렌더링
function renderUserGroupsList(groups) {
    const container = document.getElementById('user-groups-list');
    if (!container) return;

    if (!groups || groups.length === 0) {
        container.innerHTML = '<p class="text-muted">No groups assigned.</p>';
        return;
    }

    container.innerHTML = `
        <table class="table table-sm">
            <thead>
                <tr>
                    <th>Name</th>
                    <th>Code</th>
                    <th>Path</th>
                    <th></th>
                </tr>
            </thead>
            <tbody>
                ${groups.map(g => `
                    <tr>
                        <td>${g.name || '-'}</td>
                        <td><code>${g.organization_code || '-'}</code></td>
                        <td class="text-muted small">${g.path || '-'}</td>
                        <td>
                            <button class="btn btn-sm btn-outline-danger" onclick="removeUserGroupById(${g.id})">
                                Remove
                            </button>
                        </td>
                    </tr>
                `).join('')}
            </tbody>
        </table>
    `;
}

// 사용자에게 그룹 할당
window.addUserGroup = async function() {
    if (!AppState.users.selectedUser) {
        notify('warning', "Please select a user first.");
        return;
    }

    // 전체 그룹 목록 로드
    let allGroups = [];
    try {
        allGroups = await webconsolejs["common/api/services/groups_api"].getGroupList() || [];
    } catch (error) {
        console.error("Error loading group list:", error);
    }

    // 그룹 선택 모달 채우기
    const select = document.getElementById('assign-group-select');
    if (select) {
        select.innerHTML = '<option value="">Select a group</option>';
        allGroups.forEach(g => {
            const opt = document.createElement('option');
            opt.value = g.id;
            opt.textContent = g.name + (g.organization_code ? ` (${g.organization_code})` : '');
            select.appendChild(opt);
        });
    }

    const modal = new bootstrap.Modal(document.getElementById('assign-group-modal'));
    modal.show();
};

// 그룹 할당 제출
window.submitAssignGroup = async function() {
    if (!AppState.users.selectedUser) return;

    const select = document.getElementById('assign-group-select');
    if (!select || !select.value) {
        notify('warning', "Please select a group.");
        return;
    }

    const orgId = parseInt(select.value);
    try {
        await webconsolejs["common/api/services/groups_api"].assignUserGroups(
            AppState.users.selectedUser.id,
            [orgId]
        );

        const modal = bootstrap.Modal.getInstance(document.getElementById('assign-group-modal'));
        if (modal) modal.hide();

        notify('success', "Group assigned successfully.");
        await loadUserGroups(AppState.users.selectedUser.id);
        await refreshSelectedUserPlatformRoles();
    } catch (error) {
        console.error("Error assigning group:", error);
        notify('error', "Failed to assign group: " + (error.message || "Unknown error"));
    }
};

// 사용자에서 그룹 제거
window.removeUserGroupById = async function(orgId) {
    if (!AppState.users.selectedUser) return;

    if (!(await confirmCommon('Remove Group', "Are you sure you want to remove this group assignment?"))) return;

    try {
        await webconsolejs["common/api/services/groups_api"].removeUserGroup(
            AppState.users.selectedUser.id,
            orgId
        );
        notify('success', "Group removed successfully.");
        await loadUserGroups(AppState.users.selectedUser.id);
        await refreshSelectedUserPlatformRoles();
    } catch (error) {
        console.error("Error removing group:", error);
        // BUG-E6: 없는 매핑 삭제 → 400, 이미 제거된 것으로 처리
        if (error.response && error.response.status === 400) {
            await loadUserGroups(AppState.users.selectedUser.id);
        } else {
            notify('error', "Failed to remove group: " + (error.message || "Unknown error"));
        }
    }
};
