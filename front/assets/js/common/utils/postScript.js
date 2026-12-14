// cb-tumblebug v0.14 부터 배포 후 실행 명령은 postScript: { phases: [...] } 로 주고받는다.
// 이전 버전에서 저장·내보낸 JSON 은 postCommands: [...] 를 쓰므로 읽을 때는 둘 다 받는다.

// InfraDynamicReq·AutoAction 등에서 phase 배열을 꺼낸다. 없으면 빈 배열.
export function getPostScriptPhases(req) {
  const phases = req?.postScript?.phases ?? req?.postCommands;
  return Array.isArray(phases) ? phases : [];
}

// 모든 phase 의 command 를 순서대로 이어 붙인다.
export function getPostScriptCommands(req) {
  return getPostScriptPhases(req).flatMap(phase => phase?.command || []);
}

// 요청에 펼쳐 넣을 명령 필드를 만든다. 명령이 없으면 빈 객체.
// 보낼 때는 이전 이름(postCommands)을 쓴다: 0.13 은 이 이름만 알고, 0.14 는 두 이름을 모두 받는다.
export function buildPostCommands(command, userName = "cb-user") {
  if (!command || command.length === 0) return {};
  return { postCommands: [{ command, userName }] };
}
