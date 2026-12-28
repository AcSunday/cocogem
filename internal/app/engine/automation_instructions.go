package engine

import (
	"regexp"
	"strings"
)

// Instructions can only narrow a stored grant. In particular, a standalone
// "open a PR" can never enable pushing, acceptance or merging. Prefer leaving
// an ambiguous delivery instruction with the user to guessing at consent.
type deliveryLimit int

const (
	withinGrant deliveryLimit = iota
	stopAtPR
	reserveDelivery
)

var (
	requestPR      = regexp.MustCompile(`(?i)^(?:(?:请|帮我|只需|仅需|只|仅|先|就|直接)*\s*(?:开|提|提交|创建|发起|新建)(?:一个|个)?\s*(?:pr|mr|合并请求)(?:即可|就好|就行)?|(?:please )?(?:(?:only|just) )?(?:open|submit|create|raise|send) (?:a |one )?(?:pr|mr|pull request)(?: only)?)$`)
	reserveMerge   = regexp.MustCompile(`(?i)^(?:(?:先|暂时|请|暂)?(?:不要|别|不许|不准|不用|不可|不得|不)(?:自动|自行)?(?:合并|验收)|(?:等我|我来|由我|交给我|留给我)(?:自己|手动)?(?:验收|合并|确认|审核|看|审查)|(?:do not|don't|never|no) (?:auto[- ]?)?(?:merge|merging|approve)|leave (?:merging|the merge|approval) to me|i(?:'ll| will) (?:merge|approve|review)(?: it)?)$`)
	reservedAction = regexp.MustCompile(`(?i)` +
		`推送|推到|推上|上传|提交|合并|验收|同意|确认|授权|批准|准许|审批|征得|许可|发布|上线|上架|部署|发版|远端|远程|手动|人工|只读|仅供|草稿|本地|先看|等我|待我|我来|由我|我自己|让我|给我看|问我|听我|过目|点头|拍板|别动|别(?:自己|自动|擅自|自行)|不要自动|暂缓|暂时不|先不|稍后|暂停|停下|勿推|别推|不推|不要推|不能推|只做|只要方案|不做改动|不修改|禁止|不要执行|只检查|只分析|只研究|不(?:做|用|要|需)(?:跑|做|再)?(?:复核|复测|测试|验证|检查|qa)|跳过(?:复核|复测|测试|验证|检查|qa)|先讨论` +
		`|\b(?:pr|mr|pull request|merge request|push|pushing|commit|submit|approve|approval|consent|permission|authorize|authorization|ask|accept|acceptance|merge|merging|publish(?:ing)?|ship(?:ping)?|release|deploy|wait|hold|pause|stop|defer|without|manual|manually|confirm|confirmation|draft|local only|only locally|read.only|skip|no (?:tests?|qa|review)|review first|sign.off|before proceeding|check with me|show me first|don't|do not|never)\b`)
	splitDelivery = regexp.MustCompile(`(?i)[，,。!！;；\n]+|\. +| +(?:and|but) +`)
)

func instructionLimit(instruction string) deliveryLimit {
	instruction = strings.NewReplacer("’", "'", "‘", "'", "\u200b", "", "\u200d", "", "\ufeff", "").Replace(instruction)
	requested, retained := false, false
	for _, part := range splitDelivery.Split(strings.TrimSuffix(strings.TrimSpace(instruction), "."), -1) {
		part = strings.Join(strings.Fields(part), " ")
		switch {
		case requestPR.MatchString(part):
			requested = true
		case reserveMerge.MatchString(part):
			retained = true
		case reservedAction.MatchString(part):
			return reserveDelivery
		}
	}
	if requested {
		return stopAtPR
	}
	if retained {
		return reserveDelivery
	}
	return withinGrant
}
