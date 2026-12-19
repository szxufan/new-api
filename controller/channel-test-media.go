package controller

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/bits"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/dto"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// 渠道详细测试的多模态素材全部在运行时生成，不依赖仓库内的二进制文件；
// 素材内容每次随机（校验码 / 短音数 / 形状组合），模型无法脱离输入靠猜测通过。

const (
	// detailedTestCodeAlphabet 校验码字符集，去掉易混淆的 I/L/O/0/1
	detailedTestCodeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	detailedTestCodeLength   = 5

	detailedTestImageWidth  = 448
	detailedTestImageHeight = 192

	detailedTestPDFName = "detailed-test.pdf"

	detailedTestAudioSampleRate = 16000
	detailedTestAudioMinBeeps   = 2
	detailedTestAudioMaxBeeps   = 5

	detailedTestVideoWidth   = 128
	detailedTestVideoHeight  = 128
	detailedTestVideoFrames  = 3
	detailedTestVideoFrameMs = 1000
)

const (
	detailedTestImagePrompt = "Read the code word printed in the image and reply with only that code word, without any explanation."
	detailedTestPDFPrompt   = "Read the code word printed in the attached PDF and reply with only that code word, without any explanation."
	detailedTestAudioPrompt = "How many separate beeps (short tones) are in this audio? Reply with only the number, without any explanation."
	detailedTestVideoPrompt = "This video shows colored shapes, one at a time. List every shape. Reply with one line per shape in the form 'color shape' (for example: red circle), without any explanation."
)

// newDetailedTestRand 为每个多模态子项创建独立的随机源；包级变量便于测试注入固定种子
var newDetailedTestRand = func() *rand.Rand {
	now := uint64(time.Now().UnixNano())
	return rand.New(rand.NewPCG(now, now^0x9E3779B97F4A7C15))
}

func newDetailedTestCodeWord(rng *rand.Rand) string {
	codeWord := make([]byte, detailedTestCodeLength)
	for index := range codeWord {
		codeWord[index] = detailedTestCodeAlphabet[rng.IntN(len(detailedTestCodeAlphabet))]
	}
	return string(codeWord)
}

func detailedTestDataURL(mimeType string, data []byte) string {
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// ---- 图片 ----

// loadDetailedTestFont 只缓存解析后的字体；Face 含内部缓冲区，每次渲染单独创建。
// 使用 x/image 自带的 Go Bold，无需额外字体文件或依赖。
var loadDetailedTestFont = sync.OnceValues(func() (*sfnt.Font, error) {
	return sfnt.Parse(gobold.TTF)
})

// buildDetailedTestImagePNG 生成白底黑色加粗校验码的 PNG。
// 先按 2× 渲染再缩小，得到抗锯齿的清晰字形，保证经过上游缩放后视觉模型仍能读出。
func buildDetailedTestImagePNG(codeWord string) ([]byte, error) {
	const scale = 2
	parsed, err := loadDetailedTestFont()
	if err != nil {
		return nil, err
	}
	face, err := opentype.NewFace(parsed, &opentype.FaceOptions{
		Size:    float64(detailedTestImageHeight*scale) / 2,
		DPI:     72,
		Hinting: font.HintingNone,
	})
	if err != nil {
		return nil, err
	}
	defer face.Close()

	bounds := image.Rect(0, 0, detailedTestImageWidth*scale, detailedTestImageHeight*scale)
	canvas := image.NewRGBA(bounds)
	draw.Draw(canvas, bounds, image.NewUniform(color.White), image.Point{}, draw.Src)
	drawer := font.Drawer{Dst: canvas, Src: image.NewUniform(color.Black), Face: face}
	textBounds, advance := drawer.BoundString(codeWord)
	glyphHeight := textBounds.Max.Y - textBounds.Min.Y
	drawer.Dot = fixed.Point26_6{
		X: (fixed.I(bounds.Dx()) - advance) / 2,
		Y: (fixed.I(bounds.Dy())-glyphHeight)/2 - textBounds.Min.Y,
	}
	drawer.DrawString(codeWord)

	output := image.NewRGBA(image.Rect(0, 0, detailedTestImageWidth, detailedTestImageHeight))
	draw.ApproxBiLinear.Scale(output, output.Bounds(), canvas, bounds, draw.Src, nil)
	var buffer bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestCompression}
	if err = encoder.Encode(&buffer, output); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// ---- PDF ----

// buildDetailedTestPDF 生成单页 PDF，正文多次出现校验码。
// 只使用 PDF 标准字体 Helvetica，无需嵌入字体；xref 偏移按实际字节位置计算。
func buildDetailedTestPDF(codeWord string) []byte {
	// 内容流只含 ASCII 字母、数字与空白，无需转义。
	// 校验码单独占一行并使用大号字体：既便于按文本提取，也便于上游把页面渲染成图片后识别。
	content := "BT\n" +
		"/F1 28 Tf\n60 740 Td\n(Channel detailed test document) Tj\n" +
		"/F2 110 Tf\n0 -150 Td\n(" + codeWord + ") Tj\n" +
		"/F1 26 Tf\n0 -90 Td\n(Code word: " + codeWord + ") Tj\n" +
		"0 -44 Td\n(Repeat the code word above when asked.) Tj\nET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 5 0 R /F2 6 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>",
	}

	var buffer bytes.Buffer
	buffer.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for index, object := range objects {
		offsets[index] = buffer.Len()
		fmt.Fprintf(&buffer, "%d 0 obj\n%s\nendobj\n", index+1, object)
	}
	xrefOffset := buffer.Len()
	fmt.Fprintf(&buffer, "xref\n0 %d\n", len(objects)+1)
	// 每条 xref 记录固定 20 字节
	buffer.WriteString("0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&buffer, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&buffer, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOffset)
	return buffer.Bytes()
}

// ---- 音频 ----

// encodeTestWAV 将 16kHz 单声道 16bit PCM 采样封装为 WAV
func encodeTestWAV(pcm []byte) []byte {
	const (
		channels      = 1
		bitsPerSample = 16
	)
	buf := make([]byte, 44+len(pcm))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+len(pcm)))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], channels)
	binary.LittleEndian.PutUint32(buf[24:28], detailedTestAudioSampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], detailedTestAudioSampleRate*channels*bitsPerSample/8)
	binary.LittleEndian.PutUint16(buf[32:34], channels*bitsPerSample/8)
	binary.LittleEndian.PutUint16(buf[34:36], bitsPerSample)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(len(pcm)))
	copy(buf[44:], pcm)
	return buf
}

// buildDetailedTestWAV 生成 beepCount 个带静音间隔的正弦短音（16kHz 单声道 16bit）。
// 首尾加入线性淡入淡出，避免爆音被识别成额外的短音。
func buildDetailedTestWAV(beepCount int, rng *rand.Rand) []byte {
	const (
		beepSamples = detailedTestAudioSampleRate * 220 / 1000
		gapSamples  = detailedTestAudioSampleRate * 180 / 1000
		fadeSamples = detailedTestAudioSampleRate * 15 / 1000
		amplitude   = 0.8
	)
	frequencies := []float64{660, 880, 990, 1320}
	pcm := make([]byte, 2*(beepCount*beepSamples+(beepCount-1)*gapSamples))
	sample := func(index int, frequency float64, position int) {
		value := math.Sin(2 * math.Pi * frequency * float64(position) / detailedTestAudioSampleRate)
		fade := 1.0
		if position < fadeSamples {
			fade = float64(position) / float64(fadeSamples)
		} else if position >= beepSamples-fadeSamples {
			fade = float64(beepSamples-position) / float64(fadeSamples)
		}
		binary.LittleEndian.PutUint16(pcm[2*index:], uint16(int16(math.Round(amplitude*fade*value*32767))))
	}
	index := 0
	for beep := 0; beep < beepCount; beep++ {
		frequency := frequencies[rng.IntN(len(frequencies))]
		for position := 0; position < beepSamples; position++ {
			sample(index, frequency, position)
			index++
		}
		index += gapSamples
	}
	return encodeTestWAV(pcm)
}

// ---- 视频帧 ----

type detailedTestShape struct {
	name     string
	synonyms []string
	inside   func(dx, dy float64) bool // dx/dy 以画面中心为原点、取值 [-1, 1]
}

var detailedTestShapes = []detailedTestShape{
	{
		name:     "circle",
		synonyms: []string{"circular", "disk", "disc", "dot", "round", "ball"},
		inside:   func(dx, dy float64) bool { return dx*dx+dy*dy <= 0.55*0.55 },
	},
	{
		name:     "square",
		synonyms: []string{"box", "cube"},
		inside:   func(dx, dy float64) bool { return math.Abs(dx) <= 0.5 && math.Abs(dy) <= 0.5 },
	},
	{
		name:     "triangle",
		synonyms: []string{"triangular", "wedge"},
		// 顶点朝上的三角形：顶点 (0, -0.62)，底边 y = 0.46、半宽 0.62
		inside: func(dx, dy float64) bool {
			if dy < -0.62 || dy > 0.46 {
				return false
			}
			return math.Abs(dx) <= 0.62*(dy+0.62)/1.08
		},
	},
	{
		name:     "diamond",
		synonyms: []string{"rhombus", "lozenge"},
		inside:   func(dx, dy float64) bool { return math.Abs(dx)+math.Abs(dy) <= 0.62 },
	},
	{
		name:     "star",
		synonyms: []string{"asterisk"},
		inside: func(dx, dy float64) bool {
			return pointInPolygon(dx, dy, detailedTestStarVertices)
		},
	},
}

// detailedTestStarVertices 五角星顶点（顶点朝上），外径 0.64、内径 0.27
var detailedTestStarVertices = func() [][2]float64 {
	vertices := make([][2]float64, 0, 10)
	for index := 0; index < 10; index++ {
		radius := 0.64
		if index%2 == 1 {
			radius = 0.27
		}
		angle := -math.Pi/2 + float64(index)*math.Pi/5
		vertices = append(vertices, [2]float64{radius * math.Cos(angle), radius * math.Sin(angle)})
	}
	return vertices
}()

func pointInPolygon(x, y float64, polygon [][2]float64) bool {
	inside := false
	previous := len(polygon) - 1
	for index := range polygon {
		xi, yi := polygon[index][0], polygon[index][1]
		xp, yp := polygon[previous][0], polygon[previous][1]
		if (yi > y) != (yp > y) && x < (xp-xi)*(y-yi)/(yp-yi)+xi {
			inside = !inside
		}
		previous = index
	}
	return inside
}

var detailedTestColors = []struct {
	name string
	rgb  color.RGBA
}{
	{"red", color.RGBA{R: 214, G: 48, B: 49, A: 255}},
	{"green", color.RGBA{R: 30, G: 160, B: 70, A: 255}},
	{"blue", color.RGBA{R: 40, G: 100, B: 220, A: 255}},
	{"yellow", color.RGBA{R: 245, G: 200, B: 20, A: 255}},
	{"orange", color.RGBA{R: 240, G: 120, B: 20, A: 255}},
	{"purple", color.RGBA{R: 140, G: 60, B: 200, A: 255}},
	{"pink", color.RGBA{R: 235, G: 90, B: 150, A: 255}},
	{"black", color.RGBA{R: 0, G: 0, B: 0, A: 255}},
}

// detailedTestYUVFrame 一帧 4:2:0 的 YUV 平面数据（BT.601，宽高为 16 的倍数）。
// 样值取自 color.RGBToYCbCr（全范围）；由于未写 VUI，按规范解码器会当作有限范围解释，
// 画面会略偏亮偏色，不影响形状与颜色识别。
type detailedTestYUVFrame struct {
	width, height int
	y, cb, cr     []byte
}

// renderDetailedTestFrame 在白色背景中央绘制一个彩色形状。
// 每个像素做 3×3 超采样求覆盖率，得到抗锯齿边缘。
func renderDetailedTestFrame(width, height int, shape detailedTestShape, rgb color.RGBA) detailedTestYUVFrame {
	const supersample = 3
	frame := detailedTestYUVFrame{
		width:  width,
		height: height,
		y:      make([]byte, width*height),
		cb:     make([]byte, width/2*height/2),
		cr:     make([]byte, width/2*height/2),
	}
	foreground := [3]float64{float64(rgb.R), float64(rgb.G), float64(rgb.B)}
	for blockY := 0; blockY < height/2; blockY++ {
		for blockX := 0; blockX < width/2; blockX++ {
			var sumCb, sumCr float64
			for offsetY := 0; offsetY < 2; offsetY++ {
				for offsetX := 0; offsetX < 2; offsetX++ {
					x, y := blockX*2+offsetX, blockY*2+offsetY
					covered := 0
					for sampleY := 0; sampleY < supersample; sampleY++ {
						for sampleX := 0; sampleX < supersample; sampleX++ {
							dx := (float64(x)+(float64(sampleX)+0.5)/supersample)/float64(width)*2 - 1
							dy := (float64(y)+(float64(sampleY)+0.5)/supersample)/float64(height)*2 - 1
							if shape.inside(dx, dy) {
								covered++
							}
						}
					}
					alpha := float64(covered) / float64(supersample*supersample)
					r := uint8(math.Round(255 + (foreground[0]-255)*alpha))
					g := uint8(math.Round(255 + (foreground[1]-255)*alpha))
					b := uint8(math.Round(255 + (foreground[2]-255)*alpha))
					luma, cb, cr := color.RGBToYCbCr(r, g, b)
					frame.y[y*width+x] = luma
					sumCb += float64(cb)
					sumCr += float64(cr)
				}
			}
			frame.cb[blockY*width/2+blockX] = byte(math.Round(sumCb / 4))
			frame.cr[blockY*width/2+blockX] = byte(math.Round(sumCr / 4))
		}
	}
	return frame
}

// ---- H.264（Baseline，全部为 I_PCM 宏块的 IDR 帧）----
// I_PCM 宏块直接携带原始样值，无需实现变换与熵编码，是纯 Go 生成合法 H.264 的最简路径。

const (
	h264MBTypeIPCM = 25

	h264NALTypeIDR = 5
	h264NALTypeSPS = 7
	h264NALTypePPS = 8
)

type h264BitWriter struct {
	buf   []byte
	count uint // 当前字节已写入的位数
}

// u 写入 bitCount 位（高位在前）
func (w *h264BitWriter) u(bitCount int, value uint32) {
	for index := bitCount - 1; index >= 0; index-- {
		if w.count == 0 {
			w.buf = append(w.buf, 0)
		}
		w.buf[len(w.buf)-1] |= byte(value>>uint(index)&1) << (7 - w.count)
		w.count = (w.count + 1) % 8
	}
}

// ue 写入无符号 Exp-Golomb 编码
func (w *h264BitWriter) ue(value int) {
	codeNum := value + 1
	leading := bits.Len(uint(codeNum)) - 1
	w.u(leading, 0)
	w.u(leading+1, uint32(codeNum))
}

// se 写入有符号 Exp-Golomb 编码
func (w *h264BitWriter) se(value int) {
	mapped := -2 * value
	if value > 0 {
		mapped = 2*value - 1
	}
	w.ue(mapped)
}

// alignZero pcm_alignment_zero_bit：补零到字节对齐（未写满的位本来就是 0）
func (w *h264BitWriter) alignZero() {
	w.count = 0
}

// rbspTrailingBits rbsp_trailing_bits：一个 1 位后补零到字节对齐
func (w *h264BitWriter) rbspTrailingBits() {
	w.u(1, 1)
	w.count = 0
}

func (w *h264BitWriter) bytes() []byte {
	return w.buf
}

// h264Escape 插入 emulation_prevention_byte（0x03），避免 RBSP 中出现 00 00 0x 序列
func h264Escape(rbsp []byte) []byte {
	out := make([]byte, 0, len(rbsp)+len(rbsp)/64)
	zeros := 0
	for _, value := range rbsp {
		if zeros == 2 && value <= 3 {
			out = append(out, 0x03)
			zeros = 0
		}
		out = append(out, value)
		if value == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

// h264NALUnit 组装 NAL 单元：1 字节 NAL 头 + 做过防竞争处理的 RBSP。
// nal_ref_idc = 3（IDR / SPS / PPS 都必须是参考帧相关的 NAL）
func h264NALUnit(unitType int, rbsp []byte) []byte {
	nal := make([]byte, 0, len(rbsp)+2)
	nal = append(nal, byte(3<<5|unitType))
	return append(nal, h264Escape(rbsp)...)
}

// buildDetailedTestSPS 序列参数集：Baseline，CAVLC，pic_order_cnt_type = 2
func buildDetailedTestSPS(width, height int) []byte {
	writer := &h264BitWriter{}
	writer.u(8, 66)          // profile_idc：Baseline
	writer.u(8, 0xC0)        // constraint_set0（Baseline 一致性）+ constraint_set1（Constrained Baseline）
	writer.u(8, 30)          // level_idc 3.0
	writer.ue(0)             // seq_parameter_set_id
	writer.ue(0)             // log2_max_frame_num_minus4（frame_num 为 4 位）
	writer.ue(2)             // pic_order_cnt_type
	writer.ue(0)             // max_num_ref_frames
	writer.u(1, 0)           // gaps_in_frame_num_value_allowed_flag
	writer.ue(width/16 - 1)  // pic_width_in_mbs_minus1
	writer.ue(height/16 - 1) // pic_height_in_map_units_minus1
	writer.u(1, 1)           // frame_mbs_only_flag
	writer.u(1, 1)           // direct_8x8_inference_flag
	writer.u(1, 0)           // frame_cropping_flag
	writer.u(1, 0)           // vui_parameters_present_flag
	writer.rbspTrailingBits()
	return h264NALUnit(h264NALTypeSPS, writer.bytes())
}

// buildDetailedTestPPS 图像参数集：CAVLC，开启去块滤波控制以便在切片中关闭去块滤波
func buildDetailedTestPPS() []byte {
	writer := &h264BitWriter{}
	writer.ue(0)   // pic_parameter_set_id
	writer.ue(0)   // seq_parameter_set_id
	writer.u(1, 0) // entropy_coding_mode_flag（CAVLC）
	writer.u(1, 0) // bottom_field_pic_order_in_frame_present_flag
	writer.ue(0)   // num_slice_groups_minus1
	writer.ue(0)   // num_ref_idx_l0_default_active_minus1
	writer.ue(0)   // num_ref_idx_l1_default_active_minus1
	writer.u(1, 0) // weighted_pred_flag
	writer.u(2, 0) // weighted_bipred_idc
	writer.se(0)   // pic_init_qp_minus26
	writer.se(0)   // pic_init_qs_minus26
	writer.se(0)   // chroma_qp_index_offset
	writer.u(1, 1) // deblocking_filter_control_present_flag
	writer.u(1, 0) // constrained_intra_pred_flag
	writer.u(1, 0) // redundant_pic_cnt_present_flag
	writer.rbspTrailingBits()
	return h264NALUnit(h264NALTypePPS, writer.bytes())
}

// buildDetailedTestIDRSlice 把一帧编码为单个 IDR 切片，每个宏块使用 I_PCM 直接写入样值
func buildDetailedTestIDRSlice(frame detailedTestYUVFrame, idrPicID int) []byte {
	writer := &h264BitWriter{}
	writer.ue(0)        // first_mb_in_slice
	writer.ue(7)        // slice_type：I（整幅图像全为 I 切片）
	writer.ue(0)        // pic_parameter_set_id
	writer.u(4, 0)      // frame_num（IDR 帧恒为 0）
	writer.ue(idrPicID) // idr_pic_id（相邻 IDR 帧的取值必须不同）
	writer.u(1, 0)      // no_output_of_prior_pics_flag
	writer.u(1, 0)      // long_term_reference_flag
	writer.se(0)        // slice_qp_delta
	writer.ue(1)        // disable_deblocking_filter_idc = 1：关闭去块滤波，保留 I_PCM 原始样值
	for macroblockY := 0; macroblockY < frame.height/16; macroblockY++ {
		for macroblockX := 0; macroblockX < frame.width/16; macroblockX++ {
			writer.ue(h264MBTypeIPCM)
			writer.alignZero()
			for row := 0; row < 16; row++ {
				start := (macroblockY*16+row)*frame.width + macroblockX*16
				for _, value := range frame.y[start : start+16] {
					writer.u(8, uint32(value))
				}
			}
			for _, plane := range [][]byte{frame.cb, frame.cr} {
				for row := 0; row < 8; row++ {
					start := (macroblockY*8+row)*frame.width/2 + macroblockX*8
					for _, value := range plane[start : start+8] {
						writer.u(8, uint32(value))
					}
				}
			}
		}
	}
	writer.rbspTrailingBits()
	return h264NALUnit(h264NALTypeIDR, writer.bytes())
}

// ---- MP4 ----

// mp4Chunk 按大端序追加字段的 box 载荷构造器
type mp4Chunk struct {
	buf []byte
}

func (c *mp4Chunk) u32(values ...uint32) *mp4Chunk {
	for _, value := range values {
		c.buf = binary.BigEndian.AppendUint32(c.buf, value)
	}
	return c
}

func (c *mp4Chunk) u16(values ...uint16) *mp4Chunk {
	for _, value := range values {
		c.buf = binary.BigEndian.AppendUint16(c.buf, value)
	}
	return c
}

func (c *mp4Chunk) raw(values ...byte) *mp4Chunk {
	c.buf = append(c.buf, values...)
	return c
}

func mp4Box(boxType string, payload ...[]byte) []byte {
	size := 8
	for _, part := range payload {
		size += len(part)
	}
	box := make([]byte, 8, size)
	binary.BigEndian.PutUint32(box, uint32(size))
	copy(box[4:8], boxType)
	for _, part := range payload {
		box = append(box, part...)
	}
	return box
}

func mp4FullBox(boxType string, version uint8, flags uint32, payload *mp4Chunk) []byte {
	header := (&mp4Chunk{}).raw(version, byte(flags>>16), byte(flags>>8), byte(flags))
	return mp4Box(boxType, header.buf, payload.buf)
}

func appendH264LengthPrefixed(dst, nal []byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(nal)))
	return append(dst, nal...)
}

// buildDetailedTestMP4 把帧序列封装为 MP4：每个样本一个 IDR 访问单元，首帧前带 SPS/PPS。
// frameMs 为每帧的时长（毫秒），决定 stts 与轨道时长。
func buildDetailedTestMP4(frames []detailedTestYUVFrame, frameMs int) ([]byte, error) {
	if len(frames) == 0 {
		return nil, errors.New("video requires at least one frame")
	}
	width, height := frames[0].width, frames[0].height
	sps := buildDetailedTestSPS(width, height)
	pps := buildDetailedTestPPS()
	samples := make([][]byte, 0, len(frames))
	for index, frame := range frames {
		var sample []byte
		if index == 0 {
			sample = appendH264LengthPrefixed(sample, sps)
			sample = appendH264LengthPrefixed(sample, pps)
		}
		sample = appendH264LengthPrefixed(sample, buildDetailedTestIDRSlice(frame, index%2))
		samples = append(samples, sample)
	}

	ftyp := mp4Box("ftyp", []byte("isom"), (&mp4Chunk{}).u32(512).buf, []byte("isomiso2avc1mp41"))
	mdatPayload := &mp4Chunk{}
	sampleSizes := &mp4Chunk{}
	for _, sample := range samples {
		mdatPayload.raw(sample...)
		sampleSizes.u32(uint32(len(sample)))
	}
	// 全部样本放在同一个 chunk，紧跟在 ftyp + mdat 头之后
	chunkOffset := uint32(len(ftyp) + 8)
	mdat := mp4Box("mdat", mdatPayload.buf)

	const timescale = uint32(1000)
	duration := uint32(len(frames) * frameMs)
	matrix := (&mp4Chunk{}).u32(0x00010000, 0, 0, 0, 0x00010000, 0, 0, 0, 0x40000000)
	const compressorName = "new-api channel test"
	compressor := make([]byte, 32)
	compressor[0] = byte(len(compressorName))
	copy(compressor[1:], compressorName)
	avc1 := (&mp4Chunk{}).
		raw(0, 0, 0, 0, 0, 0). // reserved
		u16(1).                // data_reference_index
		u16(0, 0).             // pre_defined, reserved
		u32(0, 0, 0).          // pre_defined[3]
		u16(uint16(width), uint16(height)).
		u32(0x00480000, 0x00480000, 0). // 水平/垂直分辨率 72 dpi，reserved
		u16(1).                         // frame_count
		raw(compressor...).
		u16(0x0018, 0xFFFF) // depth = 24，pre_defined = -1
	// avcC 作为 avc1 的子 box：version / profile / compatibility / level / lengthSizeMinusOne = 3 / 1 个 SPS
	avcC := (&mp4Chunk{}).
		raw(1, 66, 0xC0, 30, 0xFC|3, 0xE0|1).
		u16(uint16(len(sps))).raw(sps...).
		raw(1). // 1 个 PPS
		u16(uint16(len(pps))).raw(pps...)
	avc1.raw(mp4Box("avcC", avcC.buf)...)

	mvhd := mp4FullBox("mvhd", 0, 0, (&mp4Chunk{}).
		u32(0, 0, timescale, duration).
		u32(0x00010000). // rate 1.0
		u16(0x0100, 0).  // volume 1.0，reserved
		u32(0, 0).
		raw(matrix.buf...).
		u32(0, 0, 0, 0, 0, 0). // pre_defined[6]
		u32(2))                // next_track_ID
	tkhd := mp4FullBox("tkhd", 0, 7, (&mp4Chunk{}).
		u32(0, 0, 1, 0, duration).
		u32(0, 0).
		u16(0, 0, 0, 0). // layer, alternate_group, volume, reserved
		raw(matrix.buf...).
		u32(uint32(width)<<16, uint32(height)<<16))
	mdhd := mp4FullBox("mdhd", 0, 0, (&mp4Chunk{}).
		u32(0, 0, timescale, duration).
		u16(0x55C4, 0)) // language = "und"（15 位压缩 + 1 位 pad），pre_defined = 0
	hdlr := mp4FullBox("hdlr", 0, 0, (&mp4Chunk{}).
		u32(0).
		raw('v', 'i', 'd', 'e').
		u32(0, 0, 0).
		raw([]byte("VideoHandler\x00")...))
	stsd := mp4FullBox("stsd", 0, 0, (&mp4Chunk{}).u32(1).raw(mp4Box("avc1", avc1.buf)...))
	stbl := mp4Box("stbl",
		stsd,
		mp4FullBox("stts", 0, 0, (&mp4Chunk{}).u32(1, uint32(len(frames)), uint32(frameMs))),
		mp4FullBox("stsc", 0, 0, (&mp4Chunk{}).u32(1, 1, uint32(len(frames)), 1)),
		mp4FullBox("stsz", 0, 0, (&mp4Chunk{}).u32(0, uint32(len(frames))).raw(sampleSizes.buf...)),
		mp4FullBox("stco", 0, 0, (&mp4Chunk{}).u32(1, chunkOffset)),
	)
	minf := mp4Box("minf",
		mp4FullBox("vmhd", 0, 1, (&mp4Chunk{}).u32(0, 0)), // graphicsmode 0，opcolor {0, 0, 0}
		mp4Box("dinf", mp4FullBox("dref", 0, 0, (&mp4Chunk{}).u32(1).raw(mp4FullBox("url ", 0, 1, &mp4Chunk{})...))),
		stbl,
	)
	mdia := mp4Box("mdia", mdhd, hdlr, minf)
	moov := mp4Box("moov", mvhd, mp4Box("trak", tkhd, mdia))

	var output bytes.Buffer
	output.Write(ftyp)
	output.Write(mdat)
	output.Write(moov)
	return output.Bytes(), nil
}

// ---- 子项夹具与答案校验 ----

// detailedModalityFixture 一个多模态子项的完整输入：提示词、两种请求格式的媒体部件、期望答案与校验函数
type detailedModalityFixture struct {
	item          string
	prompt        string
	media         dto.MediaContent // Chat Completions 格式的媒体部件
	responsesPart map[string]any   // Responses 格式的媒体部件
	expected      string           // 人类可读的期望答案
	imageURL      string           // 仅图片：用于前端预览
	verify        func(response string) bool
}

type detailedTestShapeColor struct {
	color string
	shape detailedTestShape
}

func newDetailedModalityFixture(item string, rng *rand.Rand) (detailedModalityFixture, error) {
	fixture := detailedModalityFixture{item: item}
	switch item {
	case detailedTestItemImage:
		codeWord := newDetailedTestCodeWord(rng)
		imagePNG, err := buildDetailedTestImagePNG(codeWord)
		if err != nil {
			return fixture, err
		}
		imageURL := detailedTestDataURL("image/png", imagePNG)
		fixture.prompt = detailedTestImagePrompt
		fixture.media = dto.MediaContent{
			Type:     dto.ContentTypeImageURL,
			ImageUrl: &dto.MessageImageUrl{Url: imageURL, Detail: "high"},
		}
		fixture.responsesPart = map[string]any{"type": "input_image", "image_url": imageURL, "detail": "high"}
		fixture.expected = codeWord
		fixture.imageURL = imageURL
		fixture.verify = verifyDetailedTestCodeWord(codeWord)
	case detailedTestItemPDF:
		codeWord := newDetailedTestCodeWord(rng)
		fileURL := detailedTestDataURL("application/pdf", buildDetailedTestPDF(codeWord))
		fixture.prompt = detailedTestPDFPrompt
		fixture.media = dto.MediaContent{
			Type: dto.ContentTypeFile,
			File: &dto.MessageFile{FileName: detailedTestPDFName, FileData: fileURL},
		}
		fixture.responsesPart = map[string]any{"type": "input_file", "filename": detailedTestPDFName, "file_data": fileURL}
		fixture.expected = codeWord
		fixture.verify = verifyDetailedTestCodeWord(codeWord)
	case detailedTestItemAudio:
		beepCount := detailedTestAudioMinBeeps + rng.IntN(detailedTestAudioMaxBeeps-detailedTestAudioMinBeeps+1)
		audioBase64 := base64.StdEncoding.EncodeToString(buildDetailedTestWAV(beepCount, rng))
		fixture.prompt = detailedTestAudioPrompt
		fixture.media = dto.MediaContent{
			Type:       dto.ContentTypeInputAudio,
			InputAudio: &dto.MessageInputAudio{Data: audioBase64, Format: "wav"},
		}
		fixture.responsesPart = map[string]any{
			"type":        "input_audio",
			"input_audio": map[string]any{"data": audioBase64, "format": "wav"},
		}
		fixture.expected = strconv.Itoa(beepCount)
		fixture.verify = verifyDetailedTestBeepCount(beepCount)
	case detailedTestItemVideo:
		shapeOrder := rng.Perm(len(detailedTestShapes))[:detailedTestVideoFrames]
		colorOrder := rng.Perm(len(detailedTestColors))[:detailedTestVideoFrames]
		frames := make([]detailedTestYUVFrame, 0, detailedTestVideoFrames)
		pairs := make([]detailedTestShapeColor, 0, detailedTestVideoFrames)
		expected := make([]string, 0, detailedTestVideoFrames)
		for index := range shapeOrder {
			color := detailedTestColors[colorOrder[index]]
			shape := detailedTestShapes[shapeOrder[index]]
			frames = append(frames, renderDetailedTestFrame(detailedTestVideoWidth, detailedTestVideoHeight, shape, color.rgb))
			pairs = append(pairs, detailedTestShapeColor{color: color.name, shape: shape})
			expected = append(expected, color.name+" "+shape.name)
		}
		video, err := buildDetailedTestMP4(frames, detailedTestVideoFrameMs)
		if err != nil {
			return fixture, err
		}
		videoURL := detailedTestDataURL("video/mp4", video)
		fixture.prompt = detailedTestVideoPrompt
		fixture.media = dto.MediaContent{
			Type:     dto.ContentTypeVideoUrl,
			VideoUrl: &dto.MessageVideoUrl{Url: videoURL},
		}
		// 与网关自身的 Responses ↔ Chat 转换保持一致：video_url 为 {url} 对象
		fixture.responsesPart = map[string]any{"type": "input_video", "video_url": map[string]any{"url": videoURL}}
		fixture.expected = strings.Join(expected, ", ")
		fixture.verify = verifyDetailedTestShapeList(pairs)
	default:
		return fixture, fmt.Errorf("unsupported multimodal test item %q", item)
	}
	return fixture, nil
}

// detailedTestSqueeze 小写并去掉所有非字母数字字符，使 "K7T Q2" 与 "k7tq2" 等价
func detailedTestSqueeze(response string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, response)
}

// detailedTestAnswerTokens 把回答切成小写的字母数字片段，用于整词匹配
func detailedTestAnswerTokens(response string) []string {
	return strings.FieldsFunc(strings.ToLower(response), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func verifyDetailedTestCodeWord(codeWord string) func(response string) bool {
	needle := strings.ToLower(codeWord)
	return func(response string) bool {
		return strings.Contains(detailedTestSqueeze(response), needle)
	}
}

var detailedTestNumberWords = map[string]int{"two": 2, "three": 3, "four": 4, "five": 5, "six": 6}

func verifyDetailedTestBeepCount(beepCount int) func(response string) bool {
	digits := strconv.Itoa(beepCount)
	return func(response string) bool {
		for _, token := range detailedTestAnswerTokens(response) {
			if token == digits || detailedTestNumberWords[token] == beepCount {
				return true
			}
		}
		return false
	}
}

// detailedTestTokenMatches 单个词是否匹配某个形状：兼容复数与 "star-shaped" / "triangular" 这类衍生
func detailedTestTokenMatches(token, word string, synonyms []string) bool {
	if strings.HasPrefix(token, word) {
		return true
	}
	for _, synonym := range synonyms {
		if strings.HasPrefix(token, synonym) {
			return true
		}
	}
	return false
}

// verifyDetailedTestShapeList 要求每个“颜色 + 形状”组合在回答中相邻出现
// （中间最多隔一个修饰词，如 "green colored square"）：颜色只做整词匹配，
// 且必须紧跟对应的形状，避免模型只认出颜色、形状靠猜时也被判为通过。
func verifyDetailedTestShapeList(pairs []detailedTestShapeColor) func(response string) bool {
	return func(response string) bool {
		tokens := detailedTestAnswerTokens(response)
		for _, pair := range pairs {
			matched := false
			for index, token := range tokens {
				if token != pair.color && token != pair.color+"ish" {
					continue
				}
				for _, candidate := range tokens[index+1 : min(index+3, len(tokens))] {
					if detailedTestTokenMatches(candidate, pair.shape.name, pair.shape.synonyms) {
						matched = true
						break
					}
				}
				if matched {
					break
				}
			}
			if !matched {
				return false
			}
		}
		return true
	}
}
