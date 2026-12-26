package main

import (
	"strings"
	"unicode"
)

// SegmentText 对歌词文本做自动分词（词典 + 最少词数 DP），用于生成逐词歌词时间轴。
// 返回的 token 拼接后与原文本完全一致（空格与标点也作为 token 保留）。
func SegmentText(text string) []string {
	runes := []rune(text)
	out := make([]string, 0, len(runes))
	i := 0
	for i < len(runes) {
		r := runes[i]
		switch {
		case unicode.Is(unicode.Han, r):
			j := i + 1
			for j < len(runes) && unicode.Is(unicode.Han, runes[j]) {
				j++
			}
			out = append(out, segmentHan(runes[i:j])...)
			i = j
		case isASCIIAlnum(r):
			j := i + 1
			for j < len(runes) && isASCIIAlnum(runes[j]) {
				j++
			}
			out = append(out, string(runes[i:j]))
			i = j
		default:
			out = append(out, string(r))
			i++
		}
	}
	return out
}

func isASCIIAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

// segmentHan 在一段连续汉字内做 DP 分词：最少 token 数优先，平局时优先更长的词。
func segmentHan(runes []rune) []string {
	n := len(runes)
	if n == 0 {
		return nil
	}
	dp := make([]int, n+1)
	choice := make([]int, n+1)
	for i := n - 1; i >= 0; i-- {
		dp[i] = 1 + dp[i+1]
		choice[i] = i + 1
		maxL := n - i
		if maxL > maxSegWordLen {
			maxL = maxSegWordLen
		}
		for l := 2; l <= maxL; l++ {
			if _, ok := segmentDict[string(runes[i:i+l])]; ok {
				if 1+dp[i+l] <= dp[i] {
					dp[i] = 1 + dp[i+l]
					choice[i] = i + l
				}
			}
		}
	}
	out := make([]string, 0, dp[0])
	for i := 0; i < n; {
		j := choice[i]
		out = append(out, string(runes[i:j]))
		i = j
	}
	return out
}

// segmentVocab 常用词表：覆盖演示曲库歌词与常见歌词词汇；未命中的片段自动退化为单字。
var segmentVocab = strings.Fields(`
星光 洒落 这片 海面 我们 乘着 夜色 慢慢 向前 心事 吹成 涟漪 每一 闪烁 时间 停在 一刻
一起 走过 漫长 星河 夏夜 轻轻 吹过 窗前 蝉鸣 藏进 月光 里面 笑着 说起 从前 夏天
汽水 气泡 升腾 坐在 屋顶 数着 星星 烦恼 留在 昨天 霓虹 亮起 街角 人群 雨声 穿行
听见 熟悉 旋律 橱窗 那边 飘来 城市 夜晚 点亮 等你 回头 雨停 以后 车站 安静 列车
带走 昨天 风景 水洼 倒影 一班 迟到 末班车 风铃 檐下 思念 捎给 远方 晴空 传来 声音
云朵 越过 山顶 抱着 吉他 轻声 哼唱 好心情 写成 一首歌 飞鸟 掠过 田野 上空 阳光
落在 明天 路上 世界 人生 生活 心情 故事 天空 大海 海洋 微风 雨水 雨后 城市
旋律 屋顶 屋檐 琴声 歌声 音乐 回声 远方 快乐 幸福 美好 温暖 悄悄 渐渐 静静
陌生 遥远 照亮 停在 等着 陪你 所有 以前 开始 结束 停止 继续 希望 梦想 什么 怎么
为什么 因为 所以 如果 虽然 但是 而且 然后 现在 今天 明天 昨天 时候 一个 一样 一些
一点 一切 一直 一定 已经 可以 可能 应该 需要 喜欢 想要 知道 觉得 看见 走过 走在
来到 回去 回来 起来 下去 出来 过去 未来 你们 他们 她们 它们 大家 自己 你的 我的
他的 她的 它的 这个 那个 这里 那里 这样 那样 这些 那些 是否 只有 还有 没有 不是
就是 也是 都是 正在 曾经 将会 能够 愿意 真的 好像 仿佛 就像 永远 瞬间 回忆 记忆
等待 守候 陪伴 温柔 勇敢 自由 孤独 寂寞 忧伤 岁月 年华 青春 时光 流年 季节 春天
秋天 冬天 星辰 银河 彩虹 白云 蓝天 清风 细雨 雪花 落叶 花开 花落 蝴蝶 晚霞 夕阳
黎明 清晨 黄昏 心跳 呼吸 眼睛 笑容 眼泪 双手 肩膀 拥抱 亲吻 爱情 友情 亲情 缘分
命运 坚强 平凡 简单 复杂 认真 努力 坚持 放弃 选择 决定 方向 道路 旅途 旅程 终点
起点 出发 抵达 飞翔 理想 现实 奇迹 传说 童话 城堡 花园 森林 沙漠 河流 山谷 草原
星空 夜空 流星 许愿 祈祷 祝福 感谢 抱歉 对不起 没关系 再见 你好
`)

const maxSegWordLen = 4

var segmentDict = func() map[string]struct{} {
	d := make(map[string]struct{}, len(segmentVocab)*2)
	for _, w := range segmentVocab {
		if n := len([]rune(w)); n >= 2 && n <= maxSegWordLen {
			d[w] = struct{}{}
		}
	}
	return d
}()
