package daemon

type aiDecision uint8

const (
	aiDeny aiDecision = iota
	aiAllow
	aiConfirmOnce
	aiConfirmSession
)

type aiPermission struct {
	external, sameSession, granted, highRisk, confirmSame, denyCross bool
}

func authorizeAI(p aiPermission) aiDecision {
	if p.external && !p.granted || !p.external && !p.sameSession && p.denyCross {
		return aiDeny
	}
	if p.highRisk || p.sameSession && p.confirmSame {
		return aiConfirmOnce
	}
	if p.granted || p.sameSession {
		return aiAllow
	}
	return aiConfirmSession
}
