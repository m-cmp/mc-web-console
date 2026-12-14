import { TabulatorFull as Tabulator } from "tabulator-tables";

const DOM = {
    credentialTable: document.getElementById('credential-table'),
    detailPanel: document.getElementById('credential-detail-panel'),
    detailNameLabel: document.getElementById('credential-detail-name-label'),
    detailNameText: document.getElementById('credential-detail-name-text'),
};

const AppState = {
    credentials: [],
    selectedCredential: null,
    tables: { credentialTable: null },
};

const PROVIDER_BADGE = {
    AWS: '<span class="badge bg-orange-lt">AWS</span>',
    GCP: '<span class="badge bg-blue-lt">GCP</span>',
    AZURE: '<span class="badge bg-indigo-lt">Azure</span>',
    ALIBABA: '<span class="badge bg-yellow-lt">Alibaba Cloud</span>',
    TENCENT: '<span class="badge bg-azure-lt">Tencent Cloud</span>',
};

function getProviderBadge(provider) {
    if (!provider) return '-';
    const key = (provider || '').toUpperCase();
    return PROVIDER_BADGE[key] || `<span class="badge bg-secondary-lt">${provider}</span>`;
}

function getActiveBadge(active) {
    return active
        ? '<span class="badge bg-success-lt">Active</span>'
        : '<span class="badge bg-secondary-lt">Inactive</span>';
}

// ─── TableManager ──────────────────────────────────────────────────

const TableManager = {
    initTable(data) {
        if (AppState.tables.credentialTable) {
            AppState.tables.credentialTable.replaceData(data);
            UIManager.refreshSelectedDetail(data);
            return;
        }
        AppState.tables.credentialTable = new Tabulator('#credential-table', {
            data,
            layout: 'fitColumns',
            placeholder: 'No CSP Accounts Found',
            pagination: 'local',
            paginationSize: 10,
            paginationSizeSelector: [10, 20, 50],
            paginationCounter: 'rows',
            columns: [
                {
                    formatter: 'rowSelection',
                    titleFormatter: 'rowSelection',
                    hozAlign: 'center',
                    headerSort: false,
                    width: 40,
                    cellClick(e, cell) { cell.getRow().toggleSelect(); },
                },
                { title: 'ID', field: 'id', sorter: 'number', width: 80 },
                { title: 'Name', field: 'name', sorter: 'string' },
                {
                    title: 'Provider',
                    field: 'cspType',
                    formatter(cell) { return getProviderBadge(cell.getValue()); },
                },
                {
                    title: 'Active',
                    field: 'isActive',
                    formatter(cell) { return getActiveBadge(cell.getValue()); },
                    hozAlign: 'center',
                    width: 100,
                },
                { title: 'Created At', field: 'createdAt', sorter: 'string', formatter(cell) {
                    const v = cell.getValue();
                    return v ? new Date(v).toLocaleString() : '-';
                }},
            ],
        });
        // Tabulator 5 는 생성자 옵션 rowClick 을 무시한다 — 이벤트로 등록해야 행 클릭 상세가 열린다
        AppState.tables.credentialTable.on('rowClick', (e, row) => {
            UIManager.showDetail(row.getData());
        });
    },
};

// ─── UIManager ──────────────────────────────────────────────────────

// account_info 키 → 표시 라벨 (CSP 별 필수 키: AWS·Alibaba account_id, GCP project_id, Tencent app_id, Azure subscription_id·tenant_id)
const ACCOUNT_INFO_LABELS = {
    account_id: 'Account ID',
    project_id: 'Project ID',
    subscription_id: 'Subscription ID',
    tenant_id: 'Tenant ID',
    app_id: 'App ID',
    region: 'Region',
};
// account_info 는 계정 식별 정보만 담아야 하지만, 액세스 키 등이 잘못 저장됐을 수 있어 비밀값처럼 보이는 키는 가린다
const SECRET_KEY_PATTERN = /secret|key|token|password|credential/i;
const ACCOUNT_INFO_IDENTIFIERS = new Set(Object.keys(ACCOUNT_INFO_LABELS));

function accountInfoLabel(key) {
    return ACCOUNT_INFO_LABELS[key]
        || String(key).replace(/_/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
}

function accountInfoValue(key, value) {
    const v = value == null ? '' : String(value);
    if (!v) return { text: 'Not provided', muted: true };
    if (!ACCOUNT_INFO_IDENTIFIERS.has(key) && SECRET_KEY_PATTERN.test(key)) {
        return { text: `••••••  (${v.length} chars)`, muted: false };
    }
    return { text: v, muted: false };
}

function formatDate(v) {
    return v ? new Date(v).toLocaleString() : '-';
}

function setText(id, text) {
    const el = document.getElementById(id);
    if (el) el.textContent = text == null || text === '' ? '-' : String(text);
}

// 계정 정보(account_info) 목록 — 값은 textContent 로만 넣는다
function renderAccountInfo(info) {
    const box = document.getElementById('detail-cred-account-info');
    if (!box) return;
    box.replaceChildren();
    const keys = info && typeof info === 'object' ? Object.keys(info) : [];
    if (!keys.length) {
        box.textContent = 'Not provided';
        box.classList.add('text-muted');
        return;
    }
    box.classList.remove('text-muted');
    const dl = document.createElement('dl');
    dl.className = 'row mb-0';
    keys.forEach((key) => {
        const dt = document.createElement('dt');
        dt.className = 'col-sm-4 fw-normal text-muted';
        dt.textContent = accountInfoLabel(key);
        dt.dataset.key = key;
        const { text, muted } = accountInfoValue(key, info[key]);
        const dd = document.createElement('dd');
        dd.className = 'col-sm-8 mb-1 text-break' + (muted ? ' text-muted fst-italic' : '');
        dd.textContent = text;
        dd.dataset.key = key;
        dl.append(dt, dd);
    });
    box.append(dl);
}

const UIManager = {
    showDetail(cred) {
        AppState.selectedCredential = cred;

        if (DOM.detailNameLabel) DOM.detailNameLabel.style.display = '';
        if (DOM.detailNameText) DOM.detailNameText.textContent = cred.name || '-';

        setText('detail-cred-id', cred.id);
        setText('detail-cred-name', cred.name);
        document.getElementById('detail-cred-provider').innerHTML = getProviderBadge(cred.cspType);
        document.getElementById('detail-cred-active').innerHTML = getActiveBadge(cred.isActive);
        setText('detail-cred-description', cred.description);
        setText('detail-cred-created', formatDate(cred.createdAt));
        setText('detail-cred-updated', formatDate(cred.updatedAt));
        renderAccountInfo(cred.accountInfo);

        if (DOM.detailPanel) DOM.detailPanel.style.display = '';
    },

    // 목록 재조회 후: 보던 계정이 남아 있으면 최신 값으로 다시 그리고, 없어졌으면 닫는다
    refreshSelectedDetail(list) {
        if (!AppState.selectedCredential) return;
        const current = (list || []).find((c) => String(c.id) === String(AppState.selectedCredential.id));
        if (current) UIManager.showDetail(current);
        else UIManager.hideDetail();
    },

    hideDetail() {
        AppState.selectedCredential = null;
        if (DOM.detailPanel) DOM.detailPanel.style.display = 'none';
    },
};

// ─── CspAccountManager ──────────────────────────────────────────────

const CspAccountManager = {
    async loadAccounts() {
        try {
            const accounts = await webconsolejs["common/api/services/csp_accounts_api"].listCspAccounts();
            AppState.credentials = Array.isArray(accounts) ? accounts : [];
            TableManager.initTable(AppState.credentials);
        } catch (e) {
            console.error('CSP 계정 목록 조회 실패:', e);
            TableManager.initTable([]);
        }
    },

    async createAccount() {
        const nameEl = document.getElementById('create-cred-name');
        const providerEl = document.getElementById('create-cred-provider');
        const dataEl = document.getElementById('create-cred-data');

        if (!webconsolejs['common/utils/formvalidation'].validateForm('credential-create-form')) return;

        let credData;
        try {
            credData = JSON.parse(dataEl.value);
        } catch (e) {
            webconsolejs['common/util'].showToast('Invalid JSON in Credential Data field.', 'error');
            dataEl.classList.add('is-invalid');
            return;
        }

        try {
            await webconsolejs["common/api/services/csp_accounts_api"].createCspAccount({
                name: nameEl.value.trim(),
                cspType: providerEl.value,
                credential: credData,
            });
            webconsolejs['common/util'].showToast('CSP Account created successfully.', 'success');
            bootstrap.Modal.getInstance(document.getElementById('credential-create-modal')).hide();
            await CspAccountManager.loadAccounts();
        } catch (e) {
            console.error('CSP 계정 생성 실패:', e);
            webconsolejs['common/util'].showToast('Failed to create CSP Account: ' + e.message, 'error');
        }
    },
};

// ─── Public exports ──────────────────────────────────────────────────

export function refreshCredentialList() {
    CspAccountManager.loadAccounts();
}

export function createCredential() {
    CspAccountManager.createAccount();
}

export function hideDetail() {
    UIManager.hideDetail();
}

// ─── Init ──────────────────────────────────────────────────────────

document.addEventListener('DOMContentLoaded', () => {
    CspAccountManager.loadAccounts();
});
