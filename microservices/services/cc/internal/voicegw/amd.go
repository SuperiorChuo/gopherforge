package voicegw

import "strings"

// amdPhraseGroups combines carrier early-media phrases with voicemail / answering-machine
// signatures for sub-second streaming AMD classification.
var amdPhraseGroups = []struct {
	class   string
	phrases []string
}{
	{
		class: "empty",
		phrases: []string{
			"您拨打的号码是空号", "您拨打的号码不存在", "号码不存在", "号码有误", "查无此号", "尚未开通",
			"numberdoesnotexist", "notinservice", "numberisnotassigned",
		},
	},
	{
		class: "unavailable",
		phrases: []string{
			"已关机", "暂时无法接通", "不在服务区", "已停机", "暂停服务", "无法为您接通",
			"switchedoff", "temporarilyunavailable", "outofservicearea",
		},
	},
	{
		class: "busy",
		phrases: []string{
			"正在通话中", "用户正忙", "线路正忙", "请稍后再拨",
			"lineisbusy", "userisbusy", "numberisbusy",
		},
	},
	{
		class: "machine",
		phrases: []string{
			"请留言", "嘟声后", "嘀声后", "滴声后", "语音信箱", "语音留言", "未能接听", "自动转入",
			"voicemail", "leaveamessage", "afterthetone", "afterthebeep", "atthetone", "recordyourmessage",
		},
	},
}

var amdNormalizer = strings.NewReplacer(
	" ", "", "\t", "", "\n", "", "\r", "",
	"，", "", ",", "", "。", "", ".", "",
	"！", "", "!", "", "？", "", "?", "",
	"：", "", ":", "", "；", "", ";", "",
)

// ClassifyAMD returns a high-confidence non-human AMD class ("empty", "unavailable",
// "busy", "machine") if text matches carrier or voicemail signatures, or "" otherwise.
func ClassifyAMD(text string) string {
	normalized := amdNormalizer.Replace(strings.ToLower(text))
	if normalized == "" {
		return ""
	}
	for _, g := range amdPhraseGroups {
		for _, phrase := range g.phrases {
			if strings.Contains(normalized, phrase) {
				return g.class
			}
		}
	}
	return ""
}
