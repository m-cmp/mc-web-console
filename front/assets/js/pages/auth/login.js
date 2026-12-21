// login.js 는 login.html 이 따로 불러오는 공통 번들의 전역 모듈을 쓴다.
// 그중 하나라도 네트워크 오류 등으로 로드되지 않으면, 로그인 API 는 성공한 뒤
// 토큰 저장 단계에서 "Cannot read properties of undefined" 로 멈춘다(WEB-BUG-162).
// 로그인 요청 전에 확인해서 새로고침을 안내한다.
const REQUIRED_MODULES = [
    "common/api/http",
    "common/cookie/authcookie",
    "common/storage/localstorage",
    "common/storage/sessionstorage",
];

function missingModules() {
    if (typeof webconsolejs === "undefined") {
        return REQUIRED_MODULES;
    }
    return REQUIRED_MODULES.filter(name => !webconsolejs[name]);
}

document.getElementById("loginbtn").addEventListener('click',async function () {
    const missing = missingModules();
    if (missing.length > 0) {
        console.error("Login page scripts not loaded:", missing);
        alert("The page did not load completely. Please refresh the page and try again.");
        return;
    }
    const data ={
        "request":{
            "id":document.getElementById("id").value,
            "password":document.getElementById("password").value
        }
    };
    const response = await webconsolejs["common/api/http"].commonAPIPostWithoutRetry('/api/auth/login', data);
    const isSuccess = response && response.status === 200 && response.data &&
        response.data.refresh_token && response.data.access_token;
    if (!isSuccess) {
        const errMsg = response && response.response ? (response.response.data?.message || response.message) : 'Login failed';
        alert('LoginFail\n' + (typeof errMsg === 'string' ? errMsg : JSON.stringify(errMsg)));
        document.getElementById('id').value = '';
        document.getElementById('password').value = '';
    } else {
        // 로그인 성공 시에만 토큰 저장
        try {
            await webconsolejs["common/cookie/authcookie"].updateCookieRefreshToken(response.data.refresh_token);
            await webconsolejs["common/cookie/authcookie"].updateCookieAccessToken(response.data.access_token);
            await webconsolejs["common/storage/sessionstorage"].setSessionCurrentUserToken();
            await webconsolejs["common/storage/sessionstorage"].setSessionCurrentUserRefreshToken();
            webconsolejs["common/cookie/authcookie"].startProactiveTokenRefresh();
        } catch (error) {
            console.error("Error saving tokens:", error);
            alert("Token save failed: " + error.message);
            return;
        }
        const controller = "/api/mc-iam-manager/GetAllAvailableMenus";
        const getAllAvailableMenusResponse = await webconsolejs["common/api/http"].commonAPIPost(controller);
        const menuListresponse = getAllAvailableMenusResponse.data.responseData;
        
        try{
            let tempMenulist = menuListresponse
            const menuTree = convertToMenuTree(tempMenulist);
            webconsolejs["common/storage/localstorage"].setMenuLocalStorage(menuTree)
            window.location = "/"
        } catch(error){
            console.error(error)
            alert("dynamic menu error : " + error)
            window.location = "/"
        }
    }
});

document.getElementById('id').addEventListener('keydown', function(event) {
    if (event.key === 'Enter') {
      event.preventDefault();
      document.getElementById('loginbtn').click();
    }
});

document.getElementById('password').addEventListener('keydown', function(event) {
    if (event.key === 'Enter') {
      event.preventDefault();
      document.getElementById('loginbtn').click();
    }
});






// 평면 배열을 트리 구조로 변환하는 함수
function convertToMenuTree(menuList) {
    // 1. 메뉴 맵 생성 (빠른 검색용)
    const menuMap = new Map();
    menuList.forEach(menu => {
        menuMap.set(menu.id, {
            ...menu,
            menus: []
        });
    });
    
    // 2. 트리 구조 구성
    const rootMenus = [];
    menuList.forEach(menu => {
        const menuNode = menuMap.get(menu.id);

        if (menu.parentId === 'home' || !menu.parentId) {
            // 최상위 메뉴
            rootMenus.push(menuNode);
        } else {
            // 하위 메뉴 — 부모가 응답에 없으면(orphaned) 루트로 처리
            const parentMenu = menuMap.get(menu.parentId);
            if (parentMenu) {
                parentMenu.menus.push(menuNode);
            } else {
                rootMenus.push(menuNode);
            }
        }
    });
    
    // 3. 정렬 (우선순위 -> 메뉴번호)
    const sortMenus = (menus) => {
        menus.sort((a, b) => {
            if (a.priority !== b.priority) {
                return a.priority - b.priority;
            }
            return a.menuNumber - b.menuNumber;
        });
        
        menus.forEach(menu => {
            if (menu.menus && menu.menus.length > 0) {
                sortMenus(menu.menus);
            }
        });
    };
    
    sortMenus(rootMenus);
    return rootMenus;
}