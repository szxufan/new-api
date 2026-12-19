package controller

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image/color"
	"image/png"
	"math"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func fixedDetailedTestRand() *rand.Rand {
	return rand.New(rand.NewPCG(20261218, 88))
}

func requireDetailedTestFixture(t *testing.T, item string) detailedModalityFixture {
	t.Helper()
	fixture, err := newDetailedModalityFixture(item, fixedDetailedTestRand())
	require.NoError(t, err)
	return fixture
}

// ---- 素材生成 ----

func TestBuildDetailedTestImagePNG(t *testing.T) {
	first, err := buildDetailedTestImagePNG("K7TQ2")
	require.NoError(t, err)
	second, err := buildDetailedTestImagePNG("K7TQ2")
	require.NoError(t, err)
	// 同一校验码的输出必须确定，测试才能用固定种子预判
	require.Equal(t, first, second)
	other, err := buildDetailedTestImagePNG("AB3CD")
	require.NoError(t, err)
	require.NotEqual(t, first, other)
	require.Less(t, len(first), 64*1024)

	decoded, err := png.Decode(bytes.NewReader(first))
	require.NoError(t, err)
	require.Equal(t, detailedTestImageWidth, decoded.Bounds().Dx())
	require.Equal(t, detailedTestImageHeight, decoded.Bounds().Dy())

	// 校验码必须真的画上去：图中既要有深色笔画，也要保留白底
	dark, light := 0, 0
	for y := 0; y < decoded.Bounds().Dy(); y++ {
		for x := 0; x < decoded.Bounds().Dx(); x++ {
			red, green, blue, _ := decoded.At(x, y).RGBA()
			if (red+green+blue)/3 < 0x8000 {
				dark++
			} else {
				light++
			}
		}
	}
	total := dark + light
	require.Greater(t, dark, total/10, "校验码笔画占比过低")
	require.Less(t, dark, total/2, "白底占比过低")
}

func TestBuildDetailedTestPDF(t *testing.T) {
	pdf := string(buildDetailedTestPDF("K7TQ2"))
	require.True(t, strings.HasPrefix(pdf, "%PDF-1.4\n"))
	require.True(t, strings.HasSuffix(pdf, "%%EOF\n"))
	require.Equal(t, 2, strings.Count(pdf, "K7TQ2"))

	// startxref 必须指向 xref 表，表中每条记录的偏移必须指向对应的 "N 0 obj"
	const marker = "startxref\n"
	startxref := pdf[strings.LastIndex(pdf, marker)+len(marker):]
	xrefOffset, err := strconv.Atoi(startxref[:strings.IndexByte(startxref, '\n')])
	require.NoError(t, err)
	const tableHeader = "xref\n0 7\n"
	require.True(t, strings.HasPrefix(pdf[xrefOffset:], tableHeader))
	entries := pdf[xrefOffset+len(tableHeader):]
	for objectNumber := 1; objectNumber <= 6; objectNumber++ {
		entry := entries[objectNumber*20 : (objectNumber+1)*20]
		offset, err := strconv.Atoi(entry[:10])
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(pdf[offset:], strconv.Itoa(objectNumber)+" 0 obj\n"), "对象 %d 的 xref 偏移错误", objectNumber)
	}

	// /Length 必须等于 stream 与 endstream 之间的字节数
	length, err := strconv.Atoi(regexp.MustCompile(`/Length (\d+)`).FindStringSubmatch(pdf)[1])
	require.NoError(t, err)
	stream := pdf[strings.Index(pdf, "stream\n")+len("stream\n"):]
	stream = stream[:strings.Index(stream, "\nendstream")]
	require.Equal(t, length, len(stream))
	require.Contains(t, stream, "/F2 110 Tf\n0 -150 Td\n(K7TQ2) Tj")
}

func TestBuildDetailedTestWAV(t *testing.T) {
	for beepCount := detailedTestAudioMinBeeps; beepCount <= detailedTestAudioMaxBeeps; beepCount++ {
		wav := buildDetailedTestWAV(beepCount, fixedDetailedTestRand())
		require.Equal(t, "RIFF", string(wav[0:4]))
		require.Equal(t, "WAVE", string(wav[8:12]))
		require.Equal(t, "fmt ", string(wav[12:16]))
		require.Equal(t, "data", string(wav[36:40]))
		require.Equal(t, uint32(len(wav)-8), binary.LittleEndian.Uint32(wav[4:8]))
		require.Equal(t, uint32(detailedTestAudioSampleRate), binary.LittleEndian.Uint32(wav[24:28]))
		require.Equal(t, uint16(1), binary.LittleEndian.Uint16(wav[22:24]), "单声道")
		require.Equal(t, uint16(16), binary.LittleEndian.Uint16(wav[34:36]), "16bit")
		require.Equal(t, uint32(len(wav)-44), binary.LittleEndian.Uint32(wav[40:44]))
		require.Equal(t, beepCount, countDetailedTestBeeps(t, wav[44:]), "短音数量")
	}
}

// countDetailedTestBeeps 按 10ms 窗口的能量统计由静音进入发声的次数
func countDetailedTestBeeps(t *testing.T, pcm []byte) int {
	t.Helper()
	const window = detailedTestAudioSampleRate / 100
	samples := len(pcm) / 2
	loud := make([]bool, 0, samples/window)
	for start := 0; start+window <= samples; start += window {
		sum := 0.0
		for index := 0; index < window; index++ {
			value := float64(int16(binary.LittleEndian.Uint16(pcm[2*(start+index):])))
			sum += value * value
		}
		loud = append(loud, math.Sqrt(sum/window) > 0.1*32767)
	}
	count := 0
	for index, isLoud := range loud {
		if isLoud && (index == 0 || !loud[index-1]) {
			count++
		}
	}
	return count
}

func TestRenderDetailedTestFrame(t *testing.T) {
	red := detailedTestColors[0]
	circle := detailedTestShapes[0]
	frame := renderDetailedTestFrame(detailedTestVideoWidth, detailedTestVideoHeight, circle, red.rgb)

	luma, cb, cr := color.RGBToYCbCr(red.rgb.R, red.rgb.G, red.rgb.B)
	require.Equal(t, int(luma), int(frame.y[frame.height/2*frame.width+frame.width/2]), "中心属于形状")
	require.InDelta(t, int(cb), int(frame.cb[frame.height/4*frame.width/2+frame.width/4]), 1)
	require.InDelta(t, int(cr), int(frame.cr[frame.height/4*frame.width/2+frame.width/4]), 1)

	whiteLuma, whiteCb, whiteCr := color.RGBToYCbCr(255, 255, 255)
	require.Equal(t, int(whiteLuma), int(frame.y[0]), "角落属于白色背景")
	require.Equal(t, int(whiteCb), int(frame.cb[0]))
	require.Equal(t, int(whiteCr), int(frame.cr[0]))

	// 各形状都必须在中心有像素、在角落没有像素
	for _, shape := range detailedTestShapes {
		require.True(t, shape.inside(0, 0), shape.name)
		require.False(t, shape.inside(0.98, 0.98), shape.name)
	}
}

type testMP4Box struct {
	boxType    string
	dataOffset int // 载荷在文件中的起始偏移
	payload    []byte
}

// parseTestMP4Boxes 解析同一层级的 box；full box 的 version/flags 保留在载荷中
func parseTestMP4Boxes(t *testing.T, data []byte, fileOffset int) []testMP4Box {
	t.Helper()
	var boxes []testMP4Box
	for offset := 0; offset < len(data); {
		require.GreaterOrEqual(t, len(data)-offset, 8, "box 头被截断")
		size := int(binary.BigEndian.Uint32(data[offset:]))
		require.GreaterOrEqual(t, size, 8)
		require.LessOrEqual(t, offset+size, len(data), "box %q 越界", string(data[offset+4:offset+8]))
		boxType := string(data[offset+4 : offset+8])
		boxes = append(boxes, testMP4Box{
			boxType:    boxType,
			dataOffset: fileOffset + offset + 8,
			payload:    data[offset+8 : offset+size],
		})
		offset += size
	}
	return boxes
}

func findTestMP4Box(t *testing.T, boxes []testMP4Box, boxType string) testMP4Box {
	t.Helper()
	var found []testMP4Box
	for _, box := range boxes {
		if box.boxType == boxType {
			found = append(found, box)
		}
	}
	require.Len(t, found, 1, "期望恰好一个 %q box", boxType)
	return found[0]
}

// testBitReader 测试用的 H.264 位读取器（已去除 NAL 头与防竞争字节）
type testBitReader struct {
	data []byte
	pos  int
}

func newTestBitReader(nal []byte) *testBitReader {
	var rbsp []byte
	zeros := 0
	for _, value := range nal[1:] {
		if zeros == 2 && value == 3 {
			zeros = 0
			continue
		}
		rbsp = append(rbsp, value)
		if value == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return &testBitReader{data: rbsp}
}

func (r *testBitReader) u(bitCount int) uint64 {
	value := uint64(0)
	for index := 0; index < bitCount; index++ {
		bit := r.data[r.pos/8] >> (7 - uint(r.pos%8)) & 1
		value = value<<1 | uint64(bit)
		r.pos++
	}
	return value
}

func (r *testBitReader) ue() int {
	leading := 0
	for r.u(1) == 0 {
		leading++
		if leading >= 32 {
			panic("非法的 Exp-Golomb 编码")
		}
	}
	if leading == 0 {
		return 0
	}
	return 1<<leading - 1 + int(r.u(leading))
}

func (r *testBitReader) se() int {
	value := r.ue()
	if value%2 == 0 {
		return -value / 2
	}
	return value/2 + 1
}

func (r *testBitReader) remaining() int {
	return len(r.data)*8 - r.pos
}

func TestBuildDetailedTestMP4(t *testing.T) {
	frames := []detailedTestYUVFrame{
		renderDetailedTestFrame(detailedTestVideoWidth, detailedTestVideoHeight, detailedTestShapes[0], detailedTestColors[0].rgb),
		renderDetailedTestFrame(detailedTestVideoWidth, detailedTestVideoHeight, detailedTestShapes[1], detailedTestColors[1].rgb),
		renderDetailedTestFrame(detailedTestVideoWidth, detailedTestVideoHeight, detailedTestShapes[2], detailedTestColors[2].rgb),
	}
	video, err := buildDetailedTestMP4(frames, detailedTestVideoFrameMs)
	require.NoError(t, err)
	require.Less(t, len(video), 256*1024)

	topLevel := parseTestMP4Boxes(t, video, 0)
	require.Equal(t, []string{"ftyp", "mdat", "moov"}, []string{topLevel[0].boxType, topLevel[1].boxType, topLevel[2].boxType})
	ftyp, mdat, moov := topLevel[0], topLevel[1], topLevel[2]
	require.Equal(t, "isom", string(ftyp.payload[0:4]))

	trak := findTestMP4Box(t, parseTestMP4Boxes(t, moov.payload, moov.dataOffset), "trak")
	mdia := findTestMP4Box(t, parseTestMP4Boxes(t, trak.payload, trak.dataOffset), "mdia")
	minf := findTestMP4Box(t, parseTestMP4Boxes(t, mdia.payload, mdia.dataOffset), "minf")
	stbl := findTestMP4Box(t, parseTestMP4Boxes(t, minf.payload, minf.dataOffset), "stbl")
	tables := parseTestMP4Boxes(t, stbl.payload, stbl.dataOffset)

	// 时长：3 帧 × 1000ms
	mvhd := findTestMP4Box(t, parseTestMP4Boxes(t, moov.payload, moov.dataOffset), "mvhd")
	require.Equal(t, uint32(1000), binary.BigEndian.Uint32(mvhd.payload[12:16]), "timescale")
	require.Equal(t, uint32(3*detailedTestVideoFrameMs), binary.BigEndian.Uint32(mvhd.payload[16:20]), "duration")

	// mdhd 的 language（0x55C4 = "und"）必须在 pre_defined 之前
	mdhd := findTestMP4Box(t, parseTestMP4Boxes(t, mdia.payload, mdia.dataOffset), "mdhd")
	require.Equal(t, uint32(1000), binary.BigEndian.Uint32(mdhd.payload[12:16]), "media timescale")
	require.Equal(t, uint32(3*detailedTestVideoFrameMs), binary.BigEndian.Uint32(mdhd.payload[16:20]), "media duration")
	require.Equal(t, uint16(0x55C4), binary.BigEndian.Uint16(mdhd.payload[20:22]), "language = und")
	require.Equal(t, uint16(0), binary.BigEndian.Uint16(mdhd.payload[22:24]), "pre_defined")

	stts := findTestMP4Box(t, tables, "stts")
	require.Equal(t, uint32(1), binary.BigEndian.Uint32(stts.payload[4:8]), "stts 条目数")
	require.Equal(t, uint32(len(frames)), binary.BigEndian.Uint32(stts.payload[8:12]))
	require.Equal(t, uint32(detailedTestVideoFrameMs), binary.BigEndian.Uint32(stts.payload[12:16]))

	stsc := findTestMP4Box(t, tables, "stsc")
	require.Equal(t, uint32(len(frames)), binary.BigEndian.Uint32(stsc.payload[12:16]), "单个 chunk 包含全部样本")

	stsz := findTestMP4Box(t, tables, "stsz")
	require.Equal(t, uint32(len(frames)), binary.BigEndian.Uint32(stsz.payload[8:12]), "样本数")
	sizes := make([]uint32, len(frames))
	for index := range sizes {
		sizes[index] = binary.BigEndian.Uint32(stsz.payload[12+4*index:])
	}
	payloadSize := 0
	for _, size := range sizes {
		payloadSize += int(size)
	}
	require.Equal(t, len(mdat.payload), payloadSize, "stsz 之和必须等于 mdat 载荷长度")

	stco := findTestMP4Box(t, tables, "stco")
	require.Equal(t, uint32(1), binary.BigEndian.Uint32(stco.payload[4:8]))
	require.Equal(t, uint32(mdat.dataOffset), binary.BigEndian.Uint32(stco.payload[8:12]), "chunk 偏移必须指向 mdat 载荷")

	// 样本：首帧为 SPS + PPS + IDR，其余为 IDR；全部为长度前缀 + NAL
	require.Len(t, sizes, len(frames))

	// avcC 中的 SPS/PPS 必须与首帧样本中的一致
	stsd := findTestMP4Box(t, tables, "stsd")
	require.Equal(t, uint32(1), binary.BigEndian.Uint32(stsd.payload[4:8]))
	avc1 := parseTestMP4Boxes(t, stsd.payload[8:], stsd.dataOffset+8)
	require.Equal(t, "avc1", avc1[0].boxType)
	avcC := findTestMP4Box(t, parseTestMP4Boxes(t, avc1[0].payload[78:], avc1[0].dataOffset+78), "avcC")
	require.Equal(t, []byte{1, 66, 0xC0, 30, 0xFF, 0xE1}, avcC.payload[:6])
	spsLength := int(binary.BigEndian.Uint16(avcC.payload[6:8]))
	sps := avcC.payload[8 : 8+spsLength]
	// SPS 之后是 numOfPPS（1 字节）、PPS 长度（2 字节）、PPS 数据
	ppsLength := int(binary.BigEndian.Uint16(avcC.payload[8+spsLength+1:]))
	pps := avcC.payload[11+spsLength : 11+spsLength+ppsLength]
	require.Equal(t, byte(0x67), sps[0])
	require.Equal(t, byte(0x68), pps[0])

	// 按 stsz 拆出各访问单元
	accessUnits := make([][][]byte, 0, len(frames))
	offset := 0
	for _, size := range sizes {
		unit := mdat.payload[offset : offset+int(size)]
		offset += int(size)
		var nals [][]byte
		for position := 0; position < len(unit); {
			length := int(binary.BigEndian.Uint32(unit[position:]))
			nals = append(nals, unit[position+4:position+4+length])
			position += 4 + length
		}
		accessUnits = append(accessUnits, nals)
	}
	require.Len(t, accessUnits[0], 3)
	require.Equal(t, sps, accessUnits[0][0])
	require.Equal(t, pps, accessUnits[0][1])
	for index := 1; index < len(frames); index++ {
		require.Len(t, accessUnits[index], 1)
	}

	// 按 H.264 语法解析，确认 SPS / PPS / 切片与渲染的帧一致
	spsReader := newTestBitReader(sps)
	require.Equal(t, uint64(66), spsReader.u(8), "Baseline")
	require.Equal(t, uint64(0xC0), spsReader.u(8), "constraint_set0 + constraint_set1（Constrained Baseline）")
	require.Equal(t, uint64(30), spsReader.u(8), "level_idc 3.0")
	spsReader.ue()
	log2MaxFrameNum := spsReader.ue() + 4
	require.Equal(t, 2, spsReader.ue(), "pic_order_cnt_type")
	spsReader.ue()
	spsReader.u(1)
	require.Equal(t, detailedTestVideoWidth/16, spsReader.ue()+1)
	require.Equal(t, detailedTestVideoHeight/16, spsReader.ue()+1)
	require.Equal(t, uint64(1), spsReader.u(1), "frame_mbs_only_flag")
	require.Equal(t, uint64(1), spsReader.u(1), "direct_8x8_inference_flag")
	require.Equal(t, uint64(0), spsReader.u(1), "frame_cropping_flag")
	require.Equal(t, uint64(0), spsReader.u(1), "vui_parameters_present_flag")
	requireTestTrailingBits(t, spsReader)

	ppsReader := newTestBitReader(pps)
	ppsReader.ue()
	ppsReader.ue()
	require.Equal(t, uint64(0), ppsReader.u(1), "entropy_coding_mode_flag：CAVLC")
	ppsReader.u(1)
	ppsReader.ue()
	ppsReader.ue()
	ppsReader.ue()
	ppsReader.u(1)
	ppsReader.u(2)
	ppsReader.se()
	ppsReader.se()
	ppsReader.se()
	require.Equal(t, uint64(1), ppsReader.u(1), "deblocking_filter_control_present_flag")
	ppsReader.u(1)
	ppsReader.u(1)
	requireTestTrailingBits(t, ppsReader)

	for index, frame := range frames {
		slice := accessUnits[index][len(accessUnits[index])-1]
		require.Equal(t, byte(0x65), slice[0], "IDR NAL 头")
		reader := newTestBitReader(slice)
		require.Equal(t, 0, reader.ue(), "first_mb_in_slice")
		require.Contains(t, []int{2, 7}, reader.ue(), "slice_type 必须为 I")
		require.Equal(t, 0, reader.ue(), "pic_parameter_set_id")
		require.Equal(t, uint64(0), reader.u(log2MaxFrameNum), "frame_num")
		require.Equal(t, index%2, reader.ue(), "idr_pic_id 必须在相邻 IDR 帧之间交替")
		reader.u(1)
		reader.u(1)
		reader.se()
		require.Equal(t, 1, reader.ue(), "disable_deblocking_filter_idc")

		macroblocks := 0
		for reader.remaining() > 8 {
			require.Equal(t, h264MBTypeIPCM, reader.ue())
			// pcm_alignment_zero_bit
			reader.pos = (reader.pos + 7) / 8 * 8
			macroblockX, macroblockY := macroblocks%(frame.width/16), macroblocks/(frame.width/16)
			for row := 0; row < 16; row++ {
				for column := 0; column < 16; column++ {
					expected := frame.y[(macroblockY*16+row)*frame.width+macroblockX*16+column]
					require.Equal(t, uint64(expected), reader.u(8), "luma (%d,%d)", macroblockX, macroblockY)
				}
			}
			for _, plane := range [][]byte{frame.cb, frame.cr} {
				for row := 0; row < 8; row++ {
					for column := 0; column < 8; column++ {
						expected := plane[(macroblockY*8+row)*frame.width/2+macroblockX*8+column]
						require.Equal(t, uint64(expected), reader.u(8), "chroma (%d,%d)", macroblockX, macroblockY)
					}
				}
			}
			macroblocks++
		}
		require.Equal(t, frame.width/16*frame.height/16, macroblocks)
		requireTestTrailingBits(t, reader)
	}
}

// requireTestTrailingBits 断言剩余位正好是 rbsp_trailing_bits：一个 1 后跟若干 0（不足一个字节）
func requireTestTrailingBits(t *testing.T, reader *testBitReader) {
	t.Helper()
	require.Greater(t, reader.remaining(), 0)
	require.LessOrEqual(t, reader.remaining(), 8)
	require.Equal(t, uint64(1), reader.u(1))
	for reader.remaining() > 0 {
		require.Equal(t, uint64(0), reader.u(1))
	}
}

func TestH264Escape(t *testing.T) {
	// 00 00 00 / 00 00 01 / 00 00 02 / 00 00 03 都必须被转义；连续多个 0 只在每两个后插入
	require.Equal(t, []byte{0, 0, 3, 0, 0, 3, 1, 0, 0, 3, 2, 0, 0, 3, 3, 5}, h264Escape([]byte{0, 0, 0, 0, 1, 0, 0, 2, 0, 0, 3, 5}))
	// 00 00 04 及以上不需要转义
	require.Equal(t, []byte{0, 0, 4}, h264Escape([]byte{0, 0, 4}))
	require.Equal(t, []byte{1, 2, 3}, h264Escape([]byte{1, 2, 3}))
}

// ---- 夹具、请求构造与答案校验 ----

func TestNewDetailedModalityFixture(t *testing.T) {
	t.Run("image", func(t *testing.T) {
		fixture := requireDetailedTestFixture(t, detailedTestItemImage)
		imageURL, ok := fixture.media.ImageUrl.(*dto.MessageImageUrl)
		require.True(t, ok)
		require.Equal(t, "high", imageURL.Detail)
		require.True(t, strings.HasPrefix(imageURL.Url, "data:image/png;base64,"))
		require.Equal(t, fixture.imageURL, imageURL.Url)
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(imageURL.Url, "data:image/png;base64,"))
		require.NoError(t, err)
		_, err = png.Decode(bytes.NewReader(decoded))
		require.NoError(t, err)
		require.Equal(t, dto.ContentTypeImageURL, fixture.media.Type)
		require.Equal(t, "input_image", fixture.responsesPart["type"])
		require.Len(t, fixture.expected, detailedTestCodeLength)
		for _, char := range fixture.expected {
			require.Contains(t, detailedTestCodeAlphabet, string(char))
		}
		require.True(t, fixture.verify("The code word is "+fixture.expected))
		require.False(t, fixture.verify("I cannot see any image"))
	})

	t.Run("pdf", func(t *testing.T) {
		fixture := requireDetailedTestFixture(t, detailedTestItemPDF)
		file, ok := fixture.media.File.(*dto.MessageFile)
		require.True(t, ok)
		require.Equal(t, detailedTestPDFName, file.FileName)
		require.True(t, strings.HasPrefix(file.FileData, "data:application/pdf;base64,"))
		require.Equal(t, dto.ContentTypeFile, fixture.media.Type)
		require.Equal(t, "input_file", fixture.responsesPart["type"])
		require.Equal(t, detailedTestPDFName, fixture.responsesPart["filename"])
		require.Equal(t, file.FileData, fixture.responsesPart["file_data"])
		require.Empty(t, fixture.imageURL)
		require.True(t, fixture.verify(strings.ToLower(fixture.expected)))
		require.False(t, fixture.verify("I cannot open the file"))
	})

	t.Run("audio", func(t *testing.T) {
		fixture := requireDetailedTestFixture(t, detailedTestItemAudio)
		audio, ok := fixture.media.InputAudio.(*dto.MessageInputAudio)
		require.True(t, ok)
		require.Equal(t, "wav", audio.Format)
		pcm, err := base64.StdEncoding.DecodeString(audio.Data)
		require.NoError(t, err)
		beepCount, err := strconv.Atoi(fixture.expected)
		require.NoError(t, err)
		require.GreaterOrEqual(t, beepCount, detailedTestAudioMinBeeps)
		require.LessOrEqual(t, beepCount, detailedTestAudioMaxBeeps)
		require.Equal(t, beepCount, countDetailedTestBeeps(t, pcm[44:]))
		require.Equal(t, dto.ContentTypeInputAudio, fixture.media.Type)
		require.Equal(t, "input_audio", fixture.responsesPart["type"])
		require.Equal(t, "wav", fixture.responsesPart["input_audio"].(map[string]any)["format"])
		require.True(t, fixture.verify("I hear "+fixture.expected+" beeps"))
		require.False(t, fixture.verify("I cannot hear anything"))
	})

	t.Run("video", func(t *testing.T) {
		fixture := requireDetailedTestFixture(t, detailedTestItemVideo)
		video, ok := fixture.media.VideoUrl.(*dto.MessageVideoUrl)
		require.True(t, ok)
		require.True(t, strings.HasPrefix(video.Url, "data:video/mp4;base64,"))
		require.Equal(t, dto.ContentTypeVideoUrl, fixture.media.Type)
		require.Equal(t, "input_video", fixture.responsesPart["type"])
		require.Equal(t, video.Url, fixture.responsesPart["video_url"].(map[string]any)["url"])
		pairs := strings.Split(fixture.expected, ", ")
		require.Len(t, pairs, detailedTestVideoFrames)
		require.True(t, fixture.verify(fixture.expected))
		// 顺序无关，大小写与换行不影响
		require.True(t, fixture.verify(strings.ToUpper(strings.ReplaceAll(fixture.expected, ", ", "\n"))))
		require.False(t, fixture.verify(pairs[0]+" only"))
	})

	t.Run("deterministic with the same seed", func(t *testing.T) {
		for _, item := range detailedTestModalityItems {
			first, err := newDetailedModalityFixture(item, fixedDetailedTestRand())
			require.NoError(t, err)
			second, err := newDetailedModalityFixture(item, fixedDetailedTestRand())
			require.NoError(t, err)
			require.Equal(t, first.prompt, second.prompt, item)
			require.Equal(t, first.expected, second.expected, item)
			require.Equal(t, first.media, second.media, item)
			require.Equal(t, first.responsesPart, second.responsesPart, item)
		}
	})

	t.Run("unknown item", func(t *testing.T) {
		_, err := newDetailedModalityFixture("hologram", fixedDetailedTestRand())
		require.Error(t, err)
	})
}

func TestBuildDetailedModalityRequest(t *testing.T) {
	channel := &model.Channel{}
	responsesTypes := map[string]string{
		detailedTestItemImage: "input_image",
		detailedTestItemPDF:   "input_file",
		detailedTestItemAudio: "input_audio",
		detailedTestItemVideo: "input_video",
	}
	for _, item := range detailedTestModalityItems {
		t.Run(item, func(t *testing.T) {
			fixture := requireDetailedTestFixture(t, item)

			chat := buildDetailedModalityRequest(fixture, "gpt-4o-mini", "", channel).(*dto.GeneralOpenAIRequest)
			require.False(t, *chat.Stream)
			require.Nil(t, chat.StreamOptions)
			require.Equal(t, uint(detailedToolCallOutputTokens), *chat.MaxTokens)
			require.Empty(t, chat.Tools)
			content, ok := chat.Messages[0].Content.([]dto.MediaContent)
			require.True(t, ok)
			require.Len(t, content, 2)
			require.Equal(t, dto.ContentTypeText, content[0].Type)
			require.Equal(t, fixture.prompt, content[0].Text)
			require.Equal(t, fixture.media, content[1])
			// Claude / Gemini 转换依赖 ParseContent + ToFileSource，构造出的部件必须能被识别
			parsed := chat.Messages[0].ParseContent()
			require.Len(t, parsed, 2)
			require.NotNil(t, parsed[1].ToFileSource())
			data, err := common.Marshal(chat)
			require.NoError(t, err)
			require.Equal(t, fixture.prompt, gjson.GetBytes(data, "messages.0.content.0.text").String())
			require.Equal(t, strings.ToLower(fixture.media.Type), gjson.GetBytes(data, "messages.0.content.1.type").String())

			responses := buildDetailedModalityRequest(fixture, "gpt-4o-mini", "openai-response", channel).(*dto.OpenAIResponsesRequest)
			require.False(t, *responses.Stream)
			require.Nil(t, responses.StreamOptions)
			require.Equal(t, uint(detailedToolCallOutputTokens), *responses.MaxOutputTokens)
			require.Equal(t, "user", gjson.GetBytes(responses.Input, "0.role").String())
			parts := gjson.GetBytes(responses.Input, "0.content")
			require.Len(t, parts.Array(), 2)
			require.Equal(t, "input_text", parts.Get("0.type").String())
			require.Equal(t, fixture.prompt, parts.Get("0.text").String())
			require.Equal(t, responsesTypes[item], parts.Get("1.type").String())
		})
	}

	// 多模态与工具调用的输出上限口径一致
	for _, modelName := range []string{"gpt-4o-mini", "o3-mini", "gemini-2.5-pro"} {
		fixture := requireDetailedTestFixture(t, detailedTestItemImage)
		modality := buildDetailedModalityRequest(fixture, modelName, "", channel).(*dto.GeneralOpenAIRequest)
		tool := buildDetailedToolRequest(modelName, "", channel).(*dto.GeneralOpenAIRequest)
		require.Equal(t, tool.MaxTokens, modality.MaxTokens, modelName)
		require.Equal(t, tool.MaxCompletionTokens, modality.MaxCompletionTokens, modelName)
	}
	responses := buildDetailedModalityRequest(requireDetailedTestFixture(t, detailedTestItemVideo), "gpt-5-codex", "openai-response", channel).(*dto.OpenAIResponsesRequest)
	require.Equal(t, uint(detailedToolCallReasoningOutputTokens), *responses.MaxOutputTokens)
}

func TestVerifyDetailedTestCodeWord(t *testing.T) {
	verify := verifyDetailedTestCodeWord("K7TQ2")
	for _, response := range []string{"K7TQ2", " k7tq2 ", "The code word is K7T-Q2.", "**K7T Q2**", "K7TQ2\n"} {
		require.True(t, verify(response), response)
	}
	for _, response := range []string{"", "I cannot see any image", "K7TQ3", "7TQ2", "K7TQ"} {
		require.False(t, verify(response), response)
	}
}

func TestVerifyDetailedTestBeepCount(t *testing.T) {
	verify := verifyDetailedTestBeepCount(3)
	for _, response := range []string{"3", "There are 3 beeps.", "Three", "I hear **three** beeps", "3."} {
		require.True(t, verify(response), response)
	}
	for _, response := range []string{"", "2", "13", "30", "thirteen", "I cannot hear any audio"} {
		require.False(t, verify(response), response)
	}
}

func TestVerifyDetailedTestShapeList(t *testing.T) {
	verify := verifyDetailedTestShapeList([]detailedTestShapeColor{
		{color: "red", shape: detailedTestShapes[0]},   // circle
		{color: "green", shape: detailedTestShapes[1]}, // square
		{color: "blue", shape: detailedTestShapes[2]},  // triangle
	})
	for _, response := range []string{
		"red circle\ngreen square\nblue triangle",
		"Red Circle, Green Square, Blue Triangle",
		"A red circle, a green box and a blue triangular shape",
		"blue triangle\nred circles\ngreen squares",
		"red-colored circle; green colored square; blue triangle",
	} {
		require.True(t, verify(response), response)
	}
	for _, response := range []string{
		"",
		"red circle, green square",
		"red circle, green square, blue square",
		// 颜色都对、形状全靠猜，且没有与颜色相邻
		"circle, square, triangle, in red, green and blue",
		"circle (red), square (green), triangle (blue)",
		"I cannot see any video",
	} {
		require.False(t, verify(response), response)
	}
}

// ---- 响应解析与结果汇总 ----

func TestExtractDetailedResponseText(t *testing.T) {
	tests := []struct {
		name        string
		relayFormat types.RelayFormat
		body        string
		want        string
	}{
		{
			name:        "openai keeps content and drops reasoning",
			relayFormat: types.RelayFormatOpenAI,
			body:        `{"choices":[{"message":{"role":"assistant","reasoning_content":"thinking...","content":"K7TQ2"}}]}`,
			want:        "K7TQ2",
		},
		{
			name:        "openai content parts",
			relayFormat: types.RelayFormatOpenAI,
			body:        `{"choices":[{"message":{"content":[{"type":"text","text":"K7T"},{"type":"text","text":"Q2"}]}}]}`,
			want:        "K7T\nQ2",
		},
		{
			name:        "responses reads output message text",
			relayFormat: types.RelayFormatOpenAIResponses,
			body:        `{"status":"completed","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"thinking"}]},{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":""},{"type":"output_text","text":"K7TQ2"}]}]}`,
			want:        "K7TQ2",
		},
		{
			name:        "claude keeps text blocks only",
			relayFormat: types.RelayFormatClaude,
			body:        `{"content":[{"type":"thinking","thinking":"let me look"},{"type":"text","text":"K7TQ2"}],"stop_reason":"end_turn"}`,
			want:        "K7TQ2",
		},
		{
			name:        "gemini skips thought parts",
			relayFormat: types.RelayFormatGemini,
			body:        `{"candidates":[{"content":{"parts":[{"thought":true,"text":"counting"},{"text":"3"}]}}]}`,
			want:        "3",
		},
		{
			name:        "empty content",
			relayFormat: types.RelayFormatOpenAI,
			body:        `{"choices":[{"message":{"content":null,"reasoning_content":"thinking"}}]}`,
			want:        "",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.Equal(t, test.want, extractDetailedResponseText([]byte(test.body), test.relayFormat))
		})
	}
}

func TestSummarizeDetailedModality(t *testing.T) {
	start := time.Now()
	newResult := func(relayFormat types.RelayFormat, body string) testResult {
		return testResult{
			info:            &relaycommon.RelayInfo{RelayFormat: relayFormat, StartTime: start},
			responseBody:    []byte(body),
			responseEndedAt: start.Add(400 * time.Millisecond),
		}
	}

	t.Run("passed", func(t *testing.T) {
		fixture := detailedModalityFixture{
			prompt:   "q",
			expected: "K7TQ2",
			imageURL: "data:image/png;base64,AAA",
			verify:   verifyDetailedTestCodeWord("K7TQ2"),
		}
		summary := summarizeDetailedModality(newResult(types.RelayFormatOpenAI, `{"choices":[{"message":{"content":"The code word is K7TQ2"}}]}`), fixture)
		require.Equal(t, detailedTestStatusPassed, summary.Status)
		require.Empty(t, summary.FailureReason)
		require.Equal(t, "K7TQ2", summary.Expected)
		require.Equal(t, "The code word is K7TQ2", summary.ResponseText)
		require.Equal(t, "q", summary.Question)
		require.Equal(t, "data:image/png;base64,AAA", summary.ImageURL)
		require.Equal(t, int64(400), summary.DurationMs)
	})

	t.Run("upstream error", func(t *testing.T) {
		fixture := detailedModalityFixture{verify: verifyDetailedTestCodeWord("K7TQ2")}
		result := newResult(types.RelayFormatOpenAI, "")
		result.localErr = errors.New("upstream rejected the request")
		summary := summarizeDetailedModality(result, fixture)
		require.Equal(t, detailedTestStatusFailed, summary.Status)
		require.Equal(t, detailedReasonUpstreamError, summary.FailureReason)
		require.Equal(t, "upstream rejected the request", summary.Error)
	})

	t.Run("answer mismatch", func(t *testing.T) {
		fixture := detailedModalityFixture{expected: "K7TQ2", verify: verifyDetailedTestCodeWord("K7TQ2")}
		summary := summarizeDetailedModality(newResult(types.RelayFormatOpenAI, `{"choices":[{"message":{"content":"I cannot see any image"}}]}`), fixture)
		require.Equal(t, detailedTestStatusFailed, summary.Status)
		require.Equal(t, detailedReasonAnswerMismatch, summary.FailureReason)
		require.Contains(t, summary.Error, "K7TQ2")
		require.Equal(t, "I cannot see any image", summary.ResponseText)
	})

	t.Run("empty response", func(t *testing.T) {
		fixture := detailedModalityFixture{expected: "K7TQ2", verify: verifyDetailedTestCodeWord("K7TQ2")}
		summary := summarizeDetailedModality(newResult(types.RelayFormatOpenAI, `{"choices":[{"message":{"content":null}}]}`), fixture)
		require.Equal(t, detailedTestStatusFailed, summary.Status)
		require.Equal(t, detailedReasonEmptyResponse, summary.FailureReason)
	})

	t.Run("truncated before the answer", func(t *testing.T) {
		fixture := detailedModalityFixture{expected: "K7TQ2", verify: verifyDetailedTestCodeWord("K7TQ2")}
		summary := summarizeDetailedModality(newResult(types.RelayFormatClaude, `{"content":[{"type":"text","text":"Let me think about"}],"stop_reason":"max_tokens"}`), fixture)
		require.Equal(t, detailedTestStatusFailed, summary.Status)
		require.Equal(t, detailedReasonTruncated, summary.FailureReason)
	})

	t.Run("truncated but the answer is already complete", func(t *testing.T) {
		fixture := detailedModalityFixture{expected: "K7TQ2", verify: verifyDetailedTestCodeWord("K7TQ2")}
		summary := summarizeDetailedModality(newResult(types.RelayFormatClaude, `{"content":[{"type":"text","text":"K7TQ2. Let me elaborate"}],"stop_reason":"max_tokens"}`), fixture)
		require.Equal(t, detailedTestStatusPassed, summary.Status)
	})

	t.Run("long response is truncated for display", func(t *testing.T) {
		fixture := detailedModalityFixture{verify: verifyDetailedTestCodeWord("K7TQ2")}
		long := "K7TQ2 " + strings.Repeat("细节", detailedTestResponseTextLimit)
		summary := summarizeDetailedModality(newResult(types.RelayFormatOpenAI, `{"choices":[{"message":{"content":"`+long+`"}}]}`), fixture)
		require.Equal(t, detailedTestStatusPassed, summary.Status)
		require.Len(t, []rune(summary.ResponseText), detailedTestResponseTextLimit+1)
		require.True(t, strings.HasSuffix(summary.ResponseText, "…"))
	})

	t.Run("relay information unavailable", func(t *testing.T) {
		summary := summarizeDetailedModality(testResult{}, detailedModalityFixture{verify: verifyDetailedTestCodeWord("K7TQ2")})
		require.Equal(t, detailedTestStatusFailed, summary.Status)
		require.Zero(t, summary.DurationMs)
	})
}

func TestNormalizeDetailedTestItems(t *testing.T) {
	selected, err := normalizeDetailedTestItems(nil)
	require.NoError(t, err)
	require.Equal(t, map[string]bool{
		detailedTestItemPerformance: true,
		detailedTestItemToolCall:    true,
		detailedTestItemImage:       true,
	}, selected)

	selected, err = normalizeDetailedTestItems([]string{detailedTestItemVideo, detailedTestItemImage, detailedTestItemVideo})
	require.NoError(t, err)
	require.Equal(t, map[string]bool{detailedTestItemImage: true, detailedTestItemVideo: true}, selected)

	_, err = normalizeDetailedTestItems([]string{"performance", "tool-call"})
	require.ErrorContains(t, err, `"tool-call"`)
	_, err = normalizeDetailedTestItems([]string{})
	require.Error(t, err, "显式空数组应视为客户端错误")
}
