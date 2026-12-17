import axios from 'axios';

// 활성 프로그레스 toast 추적 / Track active progress toasts
const activeProgressToasts = new Map();

/**
 * API 호출 시작 시 개별 progress toast 표시
 * Show individual progress toast when API call starts
 * 
 * @param {string} url - API URL
 * @param {string} label - 사용자에게 표시할 레이블 / Label to display to user
 * @returns {string} toastId - 생성된 toast의 ID / Created toast ID
 */
function showAPIProgressToast(url, label) {
  const toastId = `api-progress-${Date.now()}-${Math.random().toString(36).substr(2, 9)}`;
  
  const toast = webconsolejs && webconsolejs['common/utils/toast'];
  if (toast && toast.showToast) {
    // id를 지정해 띄워야 완료·실패 시 hideAPIProgressToast(toastId)로 닫힌다.
    // (showProgressToast(fileName, status)는 고정 id 'transferProgressToast'로 등록돼 닫히지 않았다)
    toast.showToast(toast.TOAST_TYPES.PROGRESS, label || 'Loading...', { id: toastId });
    
    activeProgressToasts.set(toastId, {
      url,
      label,
      startTime: Date.now()
    });
  }
  
  return toastId;
}

/**
 * API 완료 시 progress toast 제거
 * Hide progress toast when API completes
 * 
 * @param {string} toastId - 제거할 toast ID / Toast ID to remove
 * @param {boolean} success - 성공 여부 / Success status
 * @param {string} message - 완료 메시지 (선택) / Completion message (optional)
 */
function hideAPIProgressToast(toastId, success = true, message) {
  if (toastId && activeProgressToasts.has(toastId)) {
    if (webconsolejs && webconsolejs['common/utils/toast']) {
      // Progress toast 제거 / Remove progress toast
      if (webconsolejs['common/utils/toast'].hideToast) {
        webconsolejs['common/utils/toast'].hideToast(toastId);
      }
      
      // 성공/실패 toast 표시 (선택사항) / Show success/failure toast (optional)
      if (message && webconsolejs['common/util'] && webconsolejs['common/util'].showToast) {
        webconsolejs['common/util'].showToast(
          message,
          success ? 'success' : 'error',
          success ? 2000 : 5000
        );
      }
    }
    
    activeProgressToasts.delete(toastId);
  }
}

export async function commonAPIPost(url, data, attempt, options = {}) {
  // Loader Type 결정 / Determine loader type
  // options.loaderType: 'page' | 'toast' | 'none'
  const loaderType = options.loaderType || 'page'; // 기본값: page
  let toastId = null;
  
  // Loader 시작 / Start loader
  if (loaderType === 'toast') {
    toastId = showAPIProgressToast(url, options.progressLabel);
  } else if (loaderType === 'page') {
    activePageLoader();
  }
  // loaderType === 'none'이면 로더 표시 안 함 / No loader if 'none'
  
  if (attempt === undefined) {
    attempt = false;
  }
  
  // options.sensitive: 응답에 비밀값(임시자격증명, private key 등)이 들어 있는 호출 — 요청/응답 본문을 콘솔에 남기지 않는다
  const sensitive = options.sensitive === true;

  console.log("#### commonAPIPost");
  console.log("Request URL :", url);
  console.log("Request Data :", sensitive ? "[redacted]" : JSON.stringify(data));
  console.log("Loader Type :", loaderType);
  console.log("-----------------------");
  
  // Custom headers (e.g. x-request-id for tumblebug RequestMap)
  const axiosConfig = {};
  if (options.headers && typeof options.headers === 'object') {
    axiosConfig.headers = options.headers;
  }
  // options.onUploadProgress: 요청 본문 업로드 진행 콜백(axios onUploadProgress).
  // 응답을 기다리지 않고 화면을 옮기는 호출부가 "본문 전송 완료"를 확인하는 데 쓴다. 넘기지 않으면 기존과 같다.
  if (typeof options.onUploadProgress === 'function') {
    axiosConfig.onUploadProgress = options.onUploadProgress;
  }

  try {
    if (data === undefined || data === null) {
      var response = await axios.post(url, undefined, axiosConfig);
    } else if (data.formData instanceof FormData) {
      // FormData 처리 분기 - axios 사용
      console.log("FormData detected, sending with axios");
      
      // pathParams가 있으면 FormData에 추가
      if (data.pathParams) {
        for (const [key, value] of Object.entries(data.pathParams)) {
          data.formData.append(key, value);
        }
        console.log("Added pathParams to FormData:", data.pathParams);
      }
      
      // queryParams가 있으면 FormData에 추가
      if (data.queryParams) {
        for (const [key, value] of Object.entries(data.queryParams)) {
          data.formData.append(key, value);
        }
        console.log("Added queryParams to FormData:", data.queryParams);
      }
      
      // FormData 사용 시 Content-Type 헤더를 설정하지 않음
      // 브라우저가 자동으로 boundary 정보와 함께 올바른 헤더를 설정
      var response = await axios.post(url, data.formData, axiosConfig);
    } else {
      var response = await axios.post(url, data, axiosConfig);
    }
    
    console.log("#### commonAPIPost Response");
    console.log("Response status : ", response.status);
    console.log("Response from : ", url, sensitive ? "[redacted]" : response.data);
    console.log("----------------------------");
    
    // Loader 종료 / End loader
    if (loaderType === 'toast' && toastId) {
      hideAPIProgressToast(toastId, true, options.successMessage);
    } else if (loaderType === 'page') {
      deactivePageLoader();
    }
    
    return response;
  } catch (error) {
    console.log("#### commonAPIPost Error");
    console.log("Error from : ", url, error.response ? error.response.status : error.message);
    console.log("----------------------------");
    
    if (!attempt || attempt === undefined) {
      if (error.response && error.response.status === 429) {
        webconsolejs["common/util"].showToast("Too many requests. Please try again later.", 'warning');
        // Loader 종료 / End loader
        if (loaderType === 'toast' && toastId) {
          hideAPIProgressToast(toastId, false);
        } else if (loaderType === 'page') {
          deactivePageLoader();
        }
        // return error 는 호출부의 await가 정상 resolve된 것처럼 보이게 만들어
        // try/catch로 실패를 판단하는 모든 호출부가 성공 분기를 타는 버그의 원인이었음 — throw로 전파
        throw error;
      }
      // 404 에러는 데이터가 없는 정상적인 상황이므로 토큰 갱신하지 않음
      if (error.response && error.response.status === 404) {
        console.log("Resource not found (404) - this may be normal for empty data");
        // Loader 종료 / End loader
        if (loaderType === 'toast' && toastId) {
          hideAPIProgressToast(toastId, false);
        } else if (loaderType === 'page') {
          deactivePageLoader();
        }
        // 호출부가 catch(err) { if (err?.response?.status !== 404) ... } 패턴으로 throw를 전제하므로 throw 유지
        throw error;
      }
      // 401 Unauthorized는 토큰 만료 또는 인증 실패
      if (error.response && error.response.status === 401) {
        const authrefreshStatus = await webconsolejs["common/cookie/authcookie"].refreshCookieAccessToken({ force: true });
        if (authrefreshStatus) {
          console.log("refreshCookieAccessToken success. Retrying request with refreshed token...");
          // 재시도 호출이 로더를 새로 띄우므로 이번 호출의 로더는 닫는다
          if (loaderType === 'toast' && toastId) {
            hideAPIProgressToast(toastId, true);
          } else if (loaderType === 'page') {
            deactivePageLoader();
          }
          return commonAPIPost(url, data, true, options);
        } else {
          // Loader 종료 / End loader
          if (loaderType === 'toast' && toastId) {
            hideAPIProgressToast(toastId, false);
          } else if (loaderType === 'page') {
            deactivePageLoader();
          }
          webconsolejs["common/util"].showToast("Session has expired. Please login again.", 'error');
          window.location = "/auth/login";
          return;
        }
      }
      // 403 Forbidden은 권한 부족
      if (error.response && error.response.status === 403) {
        // Loader 종료 / End loader
        if (loaderType === 'toast' && toastId) {
          hideAPIProgressToast(toastId, false);
        } else if (loaderType === 'page') {
          deactivePageLoader();
        }
        if (!options.silentErrors) {
          webconsolejs["common/util"].showToast("Insufficient permissions. Please contact your administrator.", 'error');
        }
        throw error;
      }
      // 500 Internal Server Error는 서버 오류
      if (error.response && error.response.status === 500) {
        // Loader 종료 / End loader
        if (loaderType === 'toast' && toastId) {
          hideAPIProgressToast(toastId, false);
        } else if (loaderType === 'page') {
          deactivePageLoader();
        }
        // 호출부가 서버 메시지를 직접 노출하는 경우(options.suppressErrorToast) 일반 문구로 덮지 않는다.
        if (!options.suppressErrorToast && !options.silentErrors) {
          webconsolejs["common/util"].showToast("Server error occurred. Please try again later.", 'error');
        }
        throw error;
      }
    }
    
    // Loader 종료 / End loader
    if (loaderType === 'toast' && toastId) {
      hideAPIProgressToast(toastId, false);
    } else if (loaderType === 'page') {
      deactivePageLoader();
    }
    
    // options.silentErrors: 호출부가 모든 HTTP 오류(403·4xx 포함)의 사유를 직접 표시 — 공통 오류 toast를 띄우지 않는다
    // (suppressErrorToast는 500 toast만 억제한다)
    if (options.silentErrors && error.response) {
      throw error;
    }

    // 네트워크 오류나 기타 예외 상황 처리
    if (!error.response) {
      // 네트워크 오류 (서버에 연결할 수 없음)
      if (error.code === 'ECONNABORTED') {
        webconsolejs["common/util"].showToast("Request timeout. Please check your network connection and try again.", 'error');
      } else if (error.code === 'ERR_NETWORK') {
        webconsolejs["common/util"].showToast("Network connection failed. Please check your internet connection and try again.", 'error');
      } else {
        webconsolejs["common/util"].showToast("An error occurred while processing the request: " + error.message, 'error');
      }
    } else {
      // HTTP 에러가 있지만 위에서 처리되지 않은 경우
      if (error.response.status) {
        webconsolejs["common/util"].showToast("An error occurred while processing the request. (Status code: " + error.response.status + ")", 'error');
      } else {
        webconsolejs["common/util"].showToast("An error occurred while processing the request: " + error.message, 'error');
      }
    }

    throw error;
  }
}

export async function commonAPIPostWithoutRetry(url, data) {   
    try {
        let response;
        if (data === undefined) {
            response = await axios.post(url);
        } else {
            response = await axios.post(url, data);
        }
        console.log("#### commonAPIPostWithoutRetry Response");
        console.log("Response status : ", response.status);
        console.log("Response from : ",url, response.data);
        console.log("----------------------------");
        return response;
    } catch (error) {
        console.log("#### commonAPIPostWithoutRetry Error");
        console.log("Error status:", error.response ? error.response.status : "No response");
        console.log("Error message:", error.message);
        console.log("Error response data:", error.response ? error.response.data : "No response data");
        if (error.response && error.response.data) {
            if (typeof error.response.data === 'object') {
                console.log("Error response data keys:", Object.keys(error.response.data));
            }
        }
        console.log("----------------------------");
        console.log("Request failed :", error);
        
        // 에러 메시지 표시 (retry 없이)
        if (error.response) {
            if (error.response.status === 401) {
                webconsolejs["common/util"].showToast("Authentication required. Please login again.", 'error');
            } else if (error.response.status === 403) {
                webconsolejs["common/util"].showToast("Insufficient permissions. Please contact your administrator.", 'error');
            } else if (error.response.status === 404) {
                console.log("Requested resource not found.");
            } else if (error.response.status === 500) {
                webconsolejs["common/util"].showToast("Server error occurred. Please try again later.", 'error');
            } else {
                webconsolejs["common/util"].showToast("An error occurred while processing the request. (Status code: " + error.response.status + ")", 'error');
            }
        } else {
            // 네트워크 오류
            if (error.code === 'ECONNABORTED') {
                webconsolejs["common/util"].showToast("Request timeout. Please check your network connection and try again.", 'error');
            } else if (error.code === 'ERR_NETWORK') {
                webconsolejs["common/util"].showToast("Network connection failed. Please check your internet connection and try again.", 'error');
            } else {
                webconsolejs["common/util"].showToast("An error occurred while processing the request: " + error.message, 'error');
            }
        }
        
        return error;
    }
}

// 동시에 여러 API 호출이 겹칠 수 있어 단순 on/off 토글이면 안 됨 —
// 먼저 끝난 호출의 deactivate가 아직 진행 중인 다른 호출의 로더까지 꺼버리는
// 경쟁 상태가 발생한다(예: 페이지 진입 시 workspace/project 초기화 호출과
// 목록 조회 호출이 동시에 뜨는 경우). 활성 요청 수를 세어 0이 될 때만 끈다.
let activePageLoaderCount = 0;

function activePageLoader(){
    activePageLoaderCount++;
    try{
        document.getElementById("pageloader").classList.add('active');
    }catch(error){
        console.log("pageloader is not exist ")
    }
}

function deactivePageLoader(){
    activePageLoaderCount = Math.max(0, activePageLoaderCount - 1);
    if (activePageLoaderCount > 0) return;
    try{
        document.getElementById("pageloader").classList.remove('active');
    }catch(error){
        console.log("pageloader is not exist ")
    }
}

export async function commonAPIGet(url) {
    console.log("#### commonAPIGet")
    console.log("Request URL : ", url)

    const response = await axios.get(url)
        .then(function (response) {
            console.log("#### commonAPIPost Response")
            console.log("Response status : ", (response.status))
            console.log("----------------------------")
            return response
        })
        .catch(function (error) {
            console.log("#### commonAPIPost Response ERR")
            console.log("error : ", (error))
            console.log("--------------------------------")
            return error
        });

    return response
}
 