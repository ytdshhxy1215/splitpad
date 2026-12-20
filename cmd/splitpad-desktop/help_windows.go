//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

const helpStart = 300
const (
	hintMode = iota
	hintKey
	hintSecret
	hintPublic
	hintClassic
	hintHybrid
	hintRandom
	hintHardware
	hintReview
	hintEvidence
	hintSize
	hintImage
	hintPayload
	hintOutput
	hintStream
	hintMessage
	hintCipher
	hintName
	hintSource
	hintRole
	hintPeer
	hintFP
	hintVolume
	hintLesson
	hintBalance
	hintLayer
	hintFolder
)

var hints = [...]string{
	hintMode:     "密码本要先线下配对，按字节消耗材料，并验证对方签名。公钥收发只需对方公钥，不消耗密码本。公钥加密本身不能证明发送者身份。两种方式不会自动切换。",
	hintKey:      "发送时选对方给你的公钥文件，接收时选自己的私钥文件。程序根据密钥识别经典或混合后量子算法。请在确认窗口核对算法和公钥指纹，密钥不对就取消。",
	hintSecret:   "私钥用于解密，保存在自己独占的本地文件夹。文件本身没有口令保护。不要发给别人，也不要放到同步盘。丢失私钥就无法用它恢复旧密文。",
	hintPublic:   "可以把公钥文件交给朋友。通过见面等可信方式逐位核对公钥指纹，再使用它加密。重新导出会从原有私钥生成相同的公钥。",
	hintClassic:  "经典方案使用 X25519，适合与已有的 age X25519 密钥互通。它不提供后量子保护。双方都支持新版时建议选混合方案。",
	hintHybrid:   "混合后量子方案将 X25519 和 ML-KEM-768 用于同一个接收者。收件人也要支持这种 age 密钥。它是运行在普通电脑上的密码算法，无需量子硬件，也不提供信息论保密。",
	hintRandom:   "使用系统密码学随机源，适合测试和通用随机数据。输出为 .random 文件，不能当作有物理熵来源凭据的密码本。正式配对请用核验过的物理材料。",
	hintHardware: "物理采样沿用严格的硬件与审核要求。需要受支持的 Intel RDSEED、无虚拟化报告，以及匹配的审核记录和评估报告。条件不满足会停止，不会切换到系统随机源。",
	hintReview:   "选择操作者完成评估后准备的私有 JSON 审核记录。应包括处理器签名、采集源、裸机确认和评估文件摘要。格式见随附的 docs/MATERIALS.md。",
	hintEvidence: "选择审核记录所引用的原始评估报告。程序会核对文件摘要。二者均只在本机读取，文件内容的真实性需要你自行核实。",
	hintSize:     "按字节输入正整数。1 MiB 是 1,048,576 字节，1 GiB 是 1,073,741,824 字节。物理采样需按 512 字节对齐。请留足本机空间。",
	hintImage:    "选择无损 PNG 原图。嵌入时在颜色低位保存数据，会轻微改变像素，原图保持不变。隐写可能被识别，截图、缩放、转码或聊天软件压图都可能损坏数据。请以文件形式传送。",
	hintPayload:  "仅接受已经加密的 Splitpad 文件或标准二进制 age 文件。提取后还要用对应的密码本或私钥解密。图片本身不提供额外的身份认证或保密保证。",
	hintOutput:   "选择本机尚不存在的文件名。文件不会覆盖同名内容。解密后按原文件类型补上扩展名，只保存在你信任的私有目录。",
	hintStream:   "默认小文件使用 SP01，超过 8 MiB 使用 SP02 流式格式。手动打开后小文件也使用 SP02。两种格式都需要密码本，对方打开时会自动识别。",
	hintMessage:  "一条消息最多 65,536 个 UTF-8 字节，中文通常每字 3 字节。密码本计费还包括签名、长度和填充，每次至少 256 字节。重发请复制已有密文。",
	hintCipher:   "复制整行密文，包括开头的格式标记。显示时自动折行没有影响，请不要手工加空格或换行。解密后原文只显示在本页。",
	hintName:     "只在你的电脑上使用，双方名称可以不同。每次新配对都会建立一个新文件夹。下次要打开整个文件夹，不要重新导入旧材料。",
	hintSource:   "双方必须各持有同一份从未使用过的随机材料。选择完整物理生成包目录，或自行核验过的原始随机文件。普通文档、视频和系统随机文件不适合用作正式密码本。练习时请选择共享区中的合成材料。",
	hintRole:     "一人选 A，另一人选 B，两个人都能收发。每人只从自己的半本中取发送材料。同一身份只在一台设备发送，不要复制密码本重建进度。",
	hintPeer:     "请选择对方的 exchange.spkey，它含有秘密，必须通过安全的线下方式交换。不要把自己的 identity.key、密码本目录或收发记录给对方。",
	hintFP:       "指纹用于核对身份。请通过独立、可信的方式核对完整 64 位十六进制字符。练习时先在对方页面点“复制我的指纹”，再切换回来粘贴。",
	hintVolume:   "第一本默认编号 0。追加时双方使用同一未用过的编号和全新材料。切换密码本不重置消耗记录，保留旧本才能重读旧消息。",
	hintLesson:   "只创建临时存放位置、一份合成练习材料和两个独立的工作区。配对、核对、加密、复制、粘贴、解密都由你完成。退出练习会清理临时文件，不会擦除系统剪贴板。",
	hintBalance:  "显示的是本方能用来发送的剩余字节。已确认的加密可能在保存失败前就已扣除。不要通过回滚、复制或删除收发记录恢复额度。",
	hintLayer:    "需要多层保护时，先用密码本加密文件，再用对方的混合后量子公钥加密 .spmsg。收件人先解开公钥层，再用密码本核验并解密内层。两步分别确认。",
	hintFolder:   "请选自己能独占访问的本机位置。软件会在这里新建以密码本命名的子文件夹。练习时请直接选择窗口打开的当前角色文件夹。",
}

func (a *app) help(topic, x, y int) { a.btn(helpStart+topic, x, y, 23, 23, "?", helpButton) }

// TTTOOLINFOW. Native tooltips subclass the buttons, so they also track the
// child windows over EDIT fields and follow system hover and accessibility settings.
type tipInfo struct {
	size, flags    uint32
	owner          hwnd
	id             uintptr
	rect           windows.Rect
	instance       uintptr
	text           *uint16
	data, reserved uintptr
}

func (a *app) initHelp() error {
	initControls := windows.NewLazySystemDLL("comctl32.dll").NewProc("InitCommonControlsEx")
	init := [2]uint32{8, 4} // ICC_BAR_CLASSES includes tooltips
	if ok, _, _ := initControls.Call(uintptr(unsafe.Pointer(&init))); ok == 0 {
		return errors.New("cannot initialize help controls")
	}
	h, err := nativeCreate(a.window, "tooltips_class32", "", 0, 0x80000000|1|2, 8, 0, 0, 0, 0)
	if err != nil {
		return err
	}
	a.tips = h
	send(h, 0x400+24, 0, uintptr(a.px(354))) // TTM_SETMAXTIPWIDTH
	send(h, 0x400+3, 3, 320)                 // TTDT_INITIAL
	send(h, 0x400+3, 2, 18000)               // TTDT_AUTOPOP
	for i, body := range hints {
		t, err := windows.UTF16PtrFromString(body)
		if err != nil {
			return err
		}
		a.tipPins.Pin(t) // retained until the window and all its children are destroyed
		tool := tipInfo{flags: 1 | 0x10, owner: a.window, id: uintptr(a.controls[helpStart+i]), text: t}
		tool.size = uint32(unsafe.Offsetof(tool.reserved)) // TTTOOLINFO_V2_SIZE also works with comctl32 v5
		if send(h, 0x400+50, 0, uintptr(unsafe.Pointer(&tool))) == 0 {
			return errors.New("cannot register help control")
		}
	}
	return nil
}
