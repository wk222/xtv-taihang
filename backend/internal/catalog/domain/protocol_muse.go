package domain

// 【太行二开】muse_video 协议的中文名（协议本身在 provider/protocol/video_muse.go）。
// 写在新文件的 init 里，不改上游的 displayNames 表（少占一个补丁名额）。
func init() { displayNames["muse_video"] = "Muse 视频（本机，单条 ≤10 秒）" }
