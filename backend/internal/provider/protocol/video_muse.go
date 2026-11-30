package protocol

// 【太行二开】muse_video：本机 Muse（经 musebridge）的视频协议。
//
// 行为与 openai_video 完全一样（嵌入它，请求体、查询、状态词、操作表都沿用），只多一条协议层硬限制：
// 单条最长 10 秒。为什么要单独一个协议码：
//   - openai_video 的协议上限是 30 秒（给中转站用的），Muse 实际只出 ≤10 秒；
//   - 内置智能体判断「一次放不放得下成片」用的是报价：30 秒报得出价就退回「别拆段」，
//     于是 30 秒短片会被规划成一条 30 秒视频，真提交时才在上游失败。
//     把 10 秒写进协议限制，报价时就报「时长越界」，规划才会走脚本线（分镜 → 视频组 → 成片渲染）。
//
// 新文件、不改上游任何文件；协议由注册表自动进入管理端下拉（中文名缺省显示协议码）。
func init() { register(museVideo{}) }

// museVideoMaxSeconds 是 Muse 单条视频的最长秒数。
const museVideoMaxSeconds = 10

type museVideo struct{ openAIVideo }

func (museVideo) Code() string { return "muse_video" }

// VideoLimits 在 openai_video 的范围上把上限收到 10 秒（其余沿用）。
func (m museVideo) VideoLimits(operation string) (VideoLimits, bool) {
	lim, ok := m.openAIVideo.VideoLimits(operation)
	if !ok {
		return VideoLimits{}, false
	}
	lim.MaxSeconds = museVideoMaxSeconds
	return lim, true
}
