package bytes

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"sync"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// A17 半包续读（裁定书 §4 / 产品经理追加验收）
// ---------------------------------------------------------------------------

// streamPacket 是流式用例用的 5 字节报文：与基准里的 SmallPacket 同形。
type streamPacket struct {
	Magic   uint16 `deku:"endian=big"`
	Version uint8  `deku:"bits=4"`
	Type    uint8  `deku:"bits=4"`
	Length  uint16 `deku:"endian=big"`
}

var streamFrame = []byte{0x12, 0x34, 0x12, 0x00, 0x10}

func wantStreamPacket() streamPacket {
	return streamPacket{Magic: 0x1234, Version: 1, Type: 2, Length: 16}
}

// gatedReader 是一个可以分批“放行”数据的阻塞 reader：
// 没有数据时 Read 阻塞，close 之后返回 io.EOF。
type gatedReader struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	closed bool
	served chan struct{} // 每成功交出一批数据就通知一次（带缓冲）
}

func newGatedReader() *gatedReader {
	r := &gatedReader{served: make(chan struct{}, 64)}
	r.cond = sync.NewCond(&r.mu)
	return r
}

func (r *gatedReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for len(r.buf) == 0 && !r.closed {
		r.cond.Wait()
	}
	if len(r.buf) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	r.served <- struct{}{}
	return n, nil
}

func (r *gatedReader) write(b ...byte) {
	r.mu.Lock()
	r.buf = append(r.buf, b...)
	r.mu.Unlock()
	r.cond.Broadcast()
}

func (r *gatedReader) close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.cond.Broadcast()
}

// TestA17_HalfPacketSplitIntoThreeWrites 把一帧拆成三次写：
// 前两次写入之后 Decode 必须继续阻塞，第三次写齐之后才返回正确的结果。
func TestA17_HalfPacketSplitIntoThreeWrites(t *testing.T) {
	r := newGatedReader()
	d := NewDecoder(r)

	type result struct {
		pkt streamPacket
		err error
	}
	done := make(chan result, 1)
	go func() {
		var pkt streamPacket
		done <- result{pkt, d.Decode(&pkt)}
	}()

	// 第一次写：2 字节，不够 Magic + 位域……其实刚好够前 3 字节的前两个。
	r.write(streamFrame[0], streamFrame[1])
	<-r.served
	select {
	case res := <-done:
		t.Fatalf("Decode returned after the first write: %+v, err=%v", res.pkt, res.err)
	case <-time.After(50 * time.Millisecond):
	}

	// 第二次写：再来 2 字节，还差最后一个字节。
	r.write(streamFrame[2], streamFrame[3])
	<-r.served
	select {
	case res := <-done:
		t.Fatalf("Decode returned before the frame was complete: %+v, err=%v", res.pkt, res.err)
	case <-time.After(50 * time.Millisecond):
	}

	// 第三次写：最后 1 字节到齐，Decode 返回。
	r.write(streamFrame[4])
	<-r.served

	var res result
	select {
	case res = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Decode did not return after the frame was complete")
	}
	if res.err != nil {
		t.Fatalf("Decode failed: %v", res.err)
	}
	if res.pkt != wantStreamPacket() {
		t.Fatalf("decoded %+v, want %+v", res.pkt, wantStreamPacket())
	}
	if got := d.Offset(); got != int64(len(streamFrame)) {
		t.Errorf("Offset() = %d, want %d", got, len(streamFrame))
	}

	// 流结束：新帧起点返回裸 io.EOF。
	r.close()
	if err := d.Decode(&res.pkt); err != io.EOF {
		t.Errorf("Decode at stream end = %v, want bare io.EOF", err)
	}
}

// TestA17_TwoGluedFramesAreSplitCorrectly 两帧粘连：一次写入两个完整帧，
// 两次 Decode 必须各自得到一帧，帧边界不串；第三次才是 io.EOF。
func TestA17_TwoGluedAreSplitCorrectly(t *testing.T) {
	second := streamPacket{Magic: 0xBEEF, Version: 3, Type: 9, Length: 0x4142}
	secondBytes, err := Marshal(second)
	if err != nil {
		t.Fatal(err)
	}

	glued := append(append([]byte{}, streamFrame...), secondBytes...)
	d := NewDecoder(bytes.NewReader(glued))

	var first streamPacket
	if err := d.Decode(&first); err != nil {
		t.Fatalf("first Decode: %v", err)
	}
	if first != wantStreamPacket() {
		t.Fatalf("first frame = %+v, want %+v", first, wantStreamPacket())
	}
	if off := d.Offset(); off != int64(len(streamFrame)) {
		t.Errorf("Offset() after the first frame = %d, want %d", off, len(streamFrame))
	}

	var gotSecond streamPacket
	if err := d.Decode(&gotSecond); err != nil {
		t.Fatalf("second Decode: %v", err)
	}
	if gotSecond != second {
		t.Fatalf("second frame = %+v, want %+v", gotSecond, second)
	}
	if off := d.Offset(); off != int64(len(glued)) {
		t.Errorf("Offset() after the second frame = %d, want %d", off, len(glued))
	}

	var extra streamPacket
	if err := d.Decode(&extra); err != io.EOF {
		t.Errorf("Decode after both frames = %v, want bare io.EOF", err)
	}
}

// TestA17_GluedFramesWithLengthPrefix 长度前缀帧粘连：帧体内多出的字节被跳过，下一帧从帧边界开始。
func TestA17_GluedFramesWithLengthPrefix(t *testing.T) {
	body1 := append(append([]byte{}, streamFrame...), 0xAA, 0xBB) // 多 2 字节填充
	body2 := []byte{0x12, 0x34, 0x12, 0x00, 0x10}
	stream := []byte{byte(len(body1))}
	stream = append(stream, body1...)
	stream = append(stream, byte(len(body2)))
	stream = append(stream, body2...)

	d := NewDecoder(bytes.NewReader(stream))
	var first, second streamPacket
	if err := d.DecodeFrame(&first, FramePrefix{Size: 1}); err != nil {
		t.Fatalf("first DecodeFrame: %v", err)
	}
	if err := d.DecodeFrame(&second, FramePrefix{Size: 1}); err != nil {
		t.Fatalf("second DecodeFrame: %v", err)
	}
	if first != wantStreamPacket() || second != wantStreamPacket() {
		t.Fatalf("frames = %+v / %+v, want both %+v", first, second, wantStreamPacket())
	}
	if off := d.Offset(); off != int64(len(stream)) {
		t.Errorf("Offset() = %d, want %d (the padding of frame 1 is consumed)", off, len(stream))
	}
	if err := d.DecodeFrame(&second, FramePrefix{Size: 1}); err != io.EOF {
		t.Errorf("DecodeFrame at stream end = %v, want bare io.EOF", err)
	}
}

// ---------------------------------------------------------------------------
// A18 帧长非法 / 超限 / 截断
// ---------------------------------------------------------------------------

func TestA18_InvalidFramePrefixSizeIsRejectedWithoutReading(t *testing.T) {
	d := NewDecoder(bytes.NewReader([]byte{0x00, 0x05, 1, 2, 3, 4, 5}))
	var pkt streamPacket
	err := d.DecodeFrame(&pkt, FramePrefix{Size: 3})
	if err == nil {
		t.Fatal("DecodeFrame accepted a 3 byte prefix, want error")
	}
	if !bytes.Contains([]byte(err.Error()), []byte("invalid frame prefix size 3")) {
		t.Errorf("error %v does not explain the invalid size", err)
	}
	if off := d.Offset(); off != 0 {
		t.Errorf("Offset() = %d, want 0 (nothing must be read for an invalid FramePrefix)", off)
	}

	if err := d.DecodeFrame(&pkt, FramePrefix{Size: 2, Endian: ByteOrder(42)}); err == nil {
		t.Error("DecodeFrame accepted an invalid prefix endian, want error")
	}
}

func TestA18_FrameLengthSmallerThanPrefixIsRejected(t *testing.T) {
	// IncludesSelf：前缀值 1 小于 2 字节的前缀自身，帧体长度为负。
	d := NewDecoder(bytes.NewReader([]byte{0x00, 0x01, 0x12, 0x34}))
	var pkt streamPacket
	err := d.DecodeFrame(&pkt, FramePrefix{Size: 2, IncludesSelf: true})
	if err == nil {
		t.Fatal("DecodeFrame accepted a frame length smaller than the prefix, want error")
	}
	if !bytes.Contains([]byte(err.Error()), []byte("invalid frame length 1")) {
		t.Errorf("error %v does not explain the invalid length", err)
	}
}

func TestA18_ZeroLengthFrameIsUnexpectedEOF(t *testing.T) {
	// 帧长 0：报文一个字节都没有，按截断处理（io.ErrUnexpectedEOF，且不是裸 io.EOF）。
	d := NewDecoder(bytes.NewReader([]byte{0x00, 0x00}))
	var pkt streamPacket
	err := d.DecodeFrame(&pkt, FramePrefix{Size: 2})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("error = %v, want io.ErrUnexpectedEOF", err)
	}
	if errors.Is(err, io.EOF) {
		t.Errorf("error %v must not be a bare io.EOF", err)
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Errorf("error %v is not a *FieldError", err)
	}

	// 帧长非法的另一种形态：1/2/4/8 之外的前缀宽度，连同裸 io.EOF 之外的错误，都不能当成成功。
	if err := d.DecodeFrame(&pkt, FramePrefix{Size: 7}); err == nil {
		t.Error("DecodeFrame accepted a 7 byte prefix, want error")
	}
}

func TestA18_FrameOverMaxBodyIsRejected(t *testing.T) {
	stream := []byte{0x00, 0x00, 0x00, 0x09, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	d := NewDecoder(bytes.NewReader(stream), WithMaxFrameBytes(4))
	var pkt streamPacket
	err := d.DecodeFrame(&pkt, FramePrefix{Size: 4})
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("error = %v, want ErrFrameTooLarge", err)
	}

	// FramePrefix.MaxBody 优先于 Option。
	d = NewDecoder(bytes.NewReader(stream), WithMaxFrameBytes(1024))
	err = d.DecodeFrame(&pkt, FramePrefix{Size: 4, MaxBody: 8})
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("error = %v, want ErrFrameTooLarge from FramePrefix.MaxBody", err)
	}

	// 没有超限时正常解码。
	d = NewDecoder(bytes.NewReader(stream), WithMaxFrameBytes(16))
	if err := d.DecodeFrame(&pkt, FramePrefix{Size: 4}); err != nil {
		t.Fatalf("DecodeFrame within the limit failed: %v", err)
	}
	if off := d.Offset(); off != int64(len(stream)) {
		t.Errorf("Offset() = %d, want %d (the 1 padding byte of the frame is skipped)", off, len(stream))
	}
}

func TestA18_TruncatedFrameBodyIsUnexpectedEOF(t *testing.T) {
	// 前缀说帧体 5 字节，流上只有 3 字节。
	d := NewDecoder(bytes.NewReader([]byte{0x00, 0x05, 0x12, 0x34, 0x12}))
	var pkt streamPacket
	err := d.DecodeFrame(&pkt, FramePrefix{Size: 2})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("error = %v, want io.ErrUnexpectedEOF", err)
	}
	if errors.Is(err, io.EOF) {
		t.Errorf("error %v must not be a bare io.EOF", err)
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Length" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Length")
	}
	if fe.ByteOffset != 2+3 {
		t.Errorf("FieldError.ByteOffset = %d, want %d (relative to the frame start)", fe.ByteOffset, 2+3)
	}

	// 帧体本身完整、但值没有消费完时流被截断：同样是 io.ErrUnexpectedEOF。
	d = NewDecoder(bytes.NewReader([]byte{0x00, 0x07, 0x12, 0x34, 0x12, 0x00, 0x10, 0xAA}))
	err = d.DecodeFrame(&pkt, FramePrefix{Size: 2})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated padding: error = %v, want io.ErrUnexpectedEOF", err)
	}

	// 帧体完整时，值没有消费的 2 字节填充被跳过，下一帧不受影响。
	d = NewDecoder(bytes.NewReader([]byte{0x00, 0x07, 0x12, 0x34, 0x12, 0x00, 0x10, 0xAA, 0xBB, 0x00, 0x01, 0xEE}))
	if err := d.DecodeFrame(&pkt, FramePrefix{Size: 2}); err != nil {
		t.Fatalf("DecodeFrame failed: %v", err)
	}
	var next struct{ V uint8 }
	if err := d.DecodeFrame(&next, FramePrefix{Size: 2}); err != nil || next.V != 0xEE {
		t.Fatalf("next frame = %+v, err=%v; want {238}, <nil>", next, err)
	}
}

func TestA18_TruncatedFramePrefixIsUnexpectedEOF(t *testing.T) {
	// 前缀自己都没读全：帧中 EOF，不是裸 io.EOF。
	d := NewDecoder(bytes.NewReader([]byte{0x00}))
	var pkt streamPacket
	err := d.DecodeFrame(&pkt, FramePrefix{Size: 2})
	if !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		t.Fatalf("error = %v, want io.ErrUnexpectedEOF (not a bare io.EOF)", err)
	}
}

// ---------------------------------------------------------------------------
// Decoder / Encoder 的其余流式语义
// ---------------------------------------------------------------------------

func TestDecoderTruncatedFrameIsNotBareEOF(t *testing.T) {
	// Decode（无前缀）：帧中截断是 io.ErrUnexpectedEOF，只有新帧起点才是裸 io.EOF。
	d := NewDecoder(bytes.NewReader([]byte{0x12, 0x34, 0x12}))
	var pkt streamPacket
	err := d.Decode(&pkt)
	if !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		t.Fatalf("error = %v, want io.ErrUnexpectedEOF (not a bare io.EOF)", err)
	}
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Path != "Length" {
		t.Fatalf("error %v is not a *FieldError for Length", err)
	}
}

func TestDecoderEOFAfterPartialBitFieldIsUnexpectedEOF(t *testing.T) {
	// 第一个字段只有 4 位：读到这个字节就算帧已开始，之后 EOF 是截断。
	type P struct {
		Half uint8 `deku:"bits=4"`
		Rest uint8
	}
	d := NewDecoder(bytes.NewReader([]byte{0xF0}))
	var p P
	err := d.Decode(&p)
	if !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		t.Fatalf("error = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestDecoderTargetMustBeStructPointer(t *testing.T) {
	d := NewDecoder(bytes.NewReader(streamFrame))
	var pkt streamPacket
	if err := d.Decode(pkt); err == nil {
		t.Error("Decode accepted a non-pointer, want error")
	}
	if err := d.Decode(nil); err == nil {
		t.Error("Decode accepted nil, want error")
	}
	var n uint8
	if err := d.Decode(&n); err == nil {
		t.Error("Decode accepted a pointer to a non-struct, want error")
	}
	// 以上都没有消费字节。
	if err := d.Decode(&pkt); err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if pkt != wantStreamPacket() {
		t.Errorf("decoded %+v", pkt)
	}
}

func TestDecoderRoundTripsWhatTheEncoderWrites(t *testing.T) {
	type item struct {
		ID   uint16 `deku:"endian=big"`
		Name string `deku:"bytes=4"`
	}
	type msg struct {
		Kind  uint8
		Count uint8
		Items []item `deku:"count=Count"`
		Tag   string // C 字符串，读到 NUL
	}
	original := msg{Kind: 7, Count: 2, Items: []item{{1, "abcd"}, {2, "efgh"}}, Tag: "hello"}

	var buf bytes.Buffer
	enc := NewEncoder(&buf)
	for i := 0; i < 3; i++ {
		if err := enc.Encode(original); err != nil {
			t.Fatalf("Encode: %v", err)
		}
	}

	total := buf.Len()
	dec := NewDecoder(&buf)
	for i := 0; i < 3; i++ {
		var got msg
		if err := dec.Decode(&got); err != nil {
			t.Fatalf("Decode #%d: %v", i, err)
		}
		if !reflect.DeepEqual(got, original) {
			t.Fatalf("decoded %+v, want %+v", got, original)
		}
	}
	if err := dec.Decode(new(msg)); err != io.EOF {
		t.Errorf("Decode at stream end = %v, want io.EOF", err)
	}
	if off := dec.Offset(); off != int64(total) {
		t.Errorf("Offset() = %d, want %d", off, total)
	}
}

func TestEncoderNeverWritesHalfFrame(t *testing.T) {
	type msg struct {
		Count uint8
		Body  []byte `deku:"bytes=4"`
	}
	var buf bytes.Buffer
	enc := NewEncoder(&buf)
	if err := enc.Encode(msg{Count: 1, Body: []byte{1, 2}}); err == nil {
		t.Fatal("Encode accepted a wrong length, want error")
	}
	if buf.Len() != 0 {
		t.Fatalf("the writer received %d bytes from a failed Encode, want 0", buf.Len())
	}
	// 失败之后的内部缓冲被重置：下一帧不带残留。
	if err := enc.Encode(msg{Count: 1, Body: []byte{1, 2, 3, 4}}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), []byte{1, 1, 2, 3, 4}) {
		t.Fatalf("writer got %x, want 01 01020304", buf.Bytes())
	}

	// Reset 换 writer，缓冲继续复用。
	var other bytes.Buffer
	enc.Reset(&other)
	if err := enc.Encode(msg{Count: 2, Body: []byte{9, 9, 9, 9}}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(other.Bytes(), []byte{2, 9, 9, 9, 9}) {
		t.Fatalf("writer got %x, want 02 09090909", other.Bytes())
	}
}

type countingWriter struct {
	writes int
	bytes.Buffer
}

func (w *countingWriter) Write(p []byte) (int, error) {
	w.writes++
	return w.Buffer.Write(p)
}

func TestEncoderWritesEachFrameOnce(t *testing.T) {
	w := &countingWriter{}
	enc := NewEncoder(w)
	for i := 0; i < 5; i++ {
		if err := enc.Encode(wantStreamPacket()); err != nil {
			t.Fatal(err)
		}
	}
	if w.writes != 5 {
		t.Errorf("Write called %d times for 5 frames, want 5 (one Write per frame)", w.writes)
	}
	if !bytes.Equal(w.Bytes(), bytes.Repeat(streamFrame, 5)) {
		t.Errorf("written bytes = %x", w.Bytes())
	}
}

type failWriter struct{ err error }

func (w failWriter) Write([]byte) (int, error) { return 0, w.err }

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestEncoderPropagatesWriterErrors(t *testing.T) {
	myErr := errors.New("boom")
	enc := NewEncoder(failWriter{myErr})
	if err := enc.Encode(wantStreamPacket()); !errors.Is(err, myErr) {
		t.Errorf("Encode error = %v, want %v", err, myErr)
	}
	enc.Reset(shortWriter{})
	if err := enc.Encode(wantStreamPacket()); err != io.ErrShortWrite {
		t.Errorf("Encode error = %v, want io.ErrShortWrite", err)
	}
	enc.Reset(nil)
	if err := enc.Encode(wantStreamPacket()); err == nil {
		t.Error("Encode with no writer succeeded, want error")
	}
}

func TestDecoderBufferedExposesBytesAfterFrame(t *testing.T) {
	stream := append(append([]byte{}, streamFrame...), 0xEE, 0xFF)
	d := NewDecoder(bytes.NewReader(stream))
	var pkt streamPacket
	if err := d.Decode(&pkt); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(d.Buffered())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rest, []byte{0xEE, 0xFF}) {
		t.Errorf("Buffered() = %x, want eeff", rest)
	}

	// 构造参数为 nil：Option 错误与 nil reader 都延迟到 Decode 报告。
	d = NewDecoder(nil)
	if err := d.Decode(&pkt); err == nil {
		t.Error("Decode on a Decoder with a nil reader succeeded, want error")
	}
	if _, err := io.ReadAll(d.Buffered()); err != nil {
		t.Errorf("Buffered() on a nil-reader Decoder: %v", err)
	}
}

func TestDecoderWithInvalidOptionReportsErrorOnEveryCall(t *testing.T) {
	d := NewDecoder(bytes.NewReader(streamFrame), WithMaxDepth(0))
	var pkt streamPacket
	if err := d.Decode(&pkt); err == nil {
		t.Error("Decode with an invalid option succeeded, want error")
	}
	if err := d.DecodeFrame(&pkt, FramePrefix{Size: 2}); err == nil {
		t.Error("DecodeFrame with an invalid option succeeded, want error")
	}
	if off := d.Offset(); off != 0 {
		t.Errorf("Offset() = %d, want 0", off)
	}
}
