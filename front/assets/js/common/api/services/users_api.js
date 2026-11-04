// 유저 목록 조회
export async function getUserList() {
    const controller = "/api/mc-iam-manager/Listusers";
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller);
    return response.data.responseData;
}

export async function createUser(userData) {
    const controller = "/api/mc-iam-manager/Createuser";
    
    // 백엔드가 기대하는 데이터 구조로 래핑
    const requestData = {
        request: userData
    };
    
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller, requestData);
    return response;
}

// export async function getUserById(userId) {
//     const controller = "/api/mc-iam-manager/Getuserbyid";
//     const data = {
//         pathParams: {
//             "userId": userId.toString()
//         }
//     }
//     const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data);
//     console.log("getUserById response", response);
//     return response.data.responseData;
// }

export async function getUserByName(username) {
    const controller = "/api/mc-iam-manager/Getuserbyname";
    const data = {
        pathParams: {
            "username": username.toString()
        }
    }
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data);
    return response.data.responseData;
}

export async function resetUserPassword(userId, newPassword) {
    const controller = "/api/mc-iam-manager/ResetUserPassword";
    const data = {
        pathParams: { "userId": userId.toString() },
        request: { newPassword }
    };
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data);
    return response;
}

export async function updateUserStatus(userId, status) {
    const controller = "/api/mc-iam-manager/UpdateUserStatus";
    const data = {
        pathParams: { "userId": userId.toString() },
        request: { status: status }
    };
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data);
    return response;
}

export async function getUserWorkspacesByUserID(userId) {
    const controller = "/api/mc-iam-manager/Getuserworkspacesbyuserid";
    const data = {
        pathParams: {
            "userId": userId.toString()
        },
    }
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data);
    return response.data.responseData;
}

// 사용자의 워크스페이스-역할 매핑 (워크스페이스별 역할, 직접 부여분)
// 응답 항목: { user_id, workspace_id, workspace_name, role_id, role_name, ... }
export async function getUserWorkspaceRolesByUserID(userId) {
    const controller = "/api/mc-iam-manager/getUserWorkspaceAndWorkspaceRolesByUserID";
    const data = {
        pathParams: { "userId": userId.toString() },
    };
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data);
    return response.data.responseData;
}

// 사용자 유효 Platform Role (직접 부여 + 그룹 상속)
// 응답 항목: { role_id, role_name, description, source: "direct" | "group:<groupName>" }
export async function getUserEffectivePlatformRoles(userId, options = {}) {
    const controller = "/api/mc-iam-manager/getUserEffectivePlatformRoles";
    const data = {
        pathParams: { "userId": userId.toString() },
    };
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data, undefined, options);
    return response.data.responseData;
}

export async function updateUser(userId, userData) {
    const controller = "/api/mc-iam-manager/Updateuser";
    const data = {
        pathParams: { "userId": userId.toString() },
        request: userData
    };
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data);
    return response;
}

export async function deleteUser(userId) {
    const controller = "/api/mc-iam-manager/Deleteuser";
    const data = {
        pathParams: { "userId": userId.toString() }
    };
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data);
    return response;
}

function resolveWorkspaceId(workspaceId) {
    if (workspaceId) {
        return workspaceId.toString();
    }

    const workspaceApi = webconsolejs['common/api/services/workspace_api'];
    const currentWorkspace = workspaceApi?.getCurrentWorkspace?.();
    const sessionWorkspaceId = currentWorkspace?.Id ?? currentWorkspace?.id;
    return sessionWorkspaceId ? sessionWorkspaceId.toString() : '1';
}

export async function addUserRole(userId, roleData) {
    const { roleType, roleId, workspaceId } = roleData;

    if (!roleType || !roleId) {
        throw new Error('Role type and role are required.');
    }

    if (roleType === 'platform') {
        return webconsolejs['common/api/services/roles_api'].assignUserToRole(roleId, userId);
    }

    if (roleType === 'workspace') {
        return webconsolejs['common/api/services/workspace_api'].createWorkspaceUserRoleMappingByName(
            resolveWorkspaceId(workspaceId),
            roleId,
            userId
        );
    }

    if (roleType === 'csp') {
        throw new Error(
            'Direct CSP role assignment to users is not supported. Configure CSP mappings on the role instead.'
        );
    }

    throw new Error(`Unsupported role type: ${roleType}`);
}

export async function removeUserRole(userId, roleId) {
    const controller = "/api/mc-iam-manager/removePlatformRole";
    const data = {
        request: {
            userId: userId.toString(),
            roleId: roleId.toString(),
            roleType: "platform"
        }
    };
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data);
    return response;
}

// 특정 워크스페이스에서 사용자의 역할 하나를 제거 (다른 워크스페이스의 같은 역할은 유지)
export async function removeUserWorkspaceRole(userId, workspaceId, roleId) {
    const controller = "/api/mc-iam-manager/removeWorkspaceRole";
    const data = {
        request: {
            userId: userId.toString(),
            workspaceId: workspaceId.toString(),
            roleId: roleId.toString()
        }
    };
    const response = await webconsolejs["common/api/http"].commonAPIPost(controller, data);
    return response;
}
