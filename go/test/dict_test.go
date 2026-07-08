package test

import (
	"bytes"
	"testing"

	pickle "github.com/kisielk/og-rek"
	modal "github.com/modal-labs/modal-client/go"
	"github.com/modal-labs/modal-client/go/internal/grpcmock"
	pb "github.com/modal-labs/modal-client/go/proto/modal_proto"
	"github.com/onsi/gomega"
	"google.golang.org/protobuf/types/known/emptypb"
)

// pickleValue encodes a value the same way the server would return it, so that
// Dict's pickleDeserialize round-trips it back to a Go value in tests.
func pickleValue(t *testing.T, v any) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := pickle.NewEncoder(&buf).Encode(v); err != nil {
		t.Fatalf("pickle encode: %v", err)
	}
	return buf.Bytes()
}

// mockDict returns a Dict handle backed by a single DictGetOrCreate mock.
func mockDict(t *testing.T, mock *grpcmock.MockClient, dictID string) *modal.Dict {
	t.Helper()
	g := gomega.NewWithT(t)
	grpcmock.HandleUnary(mock, "/DictGetOrCreate",
		func(req *pb.DictGetOrCreateRequest) (*pb.DictGetOrCreateResponse, error) {
			return pb.DictGetOrCreateResponse_builder{DictId: dictID}.Build(), nil
		},
	)
	d, err := mock.Dicts.FromName(t.Context(), "test-dict", &modal.DictFromNameParams{CreateIfMissing: true})
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(d.DictID).To(gomega.Equal(dictID))
	return d
}

func TestDictFromNameNotFound(t *testing.T) {
	t.Parallel()
	g := gomega.NewWithT(t)
	mock := newGRPCMockClient(t)

	grpcmock.HandleUnary(mock, "/DictGetOrCreate",
		func(req *pb.DictGetOrCreateRequest) (*pb.DictGetOrCreateResponse, error) {
			return nil, modal.NotFoundError{Exception: "Dict 'missing' not found"}
		},
	)
	_, err := mock.Dicts.FromName(t.Context(), "missing", nil)
	g.Expect(err).Should(gomega.MatchError(gomega.ContainSubstring("Dict 'missing' not found")))
	g.Expect(mock.AssertExhausted()).ShouldNot(gomega.HaveOccurred())
}

func TestDictPutAndGet(t *testing.T) {
	t.Parallel()
	g := gomega.NewWithT(t)
	ctx := t.Context()
	mock := newGRPCMockClient(t)
	d := mockDict(t, mock, "di-put-get")

	// Put "hello" -> "world". Verify the key is serialized to cloudpickle bytes.
	grpcmock.HandleUnary(mock, "/DictUpdate",
		func(req *pb.DictUpdateRequest) (*pb.DictUpdateResponse, error) {
			g.Expect(req.GetDictId()).To(gomega.Equal("di-put-get"))
			g.Expect(req.GetUpdates()).To(gomega.HaveLen(1))
			// cloudpickle.dumps("hello", protocol=4)
			wantKey := []byte{0x80, 0x04, 0x95, 0x09, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x8c, 0x05, 'h', 'e', 'l', 'l', 'o', 0x94, 0x2e}
			g.Expect(req.GetUpdates()[0].GetKey()).To(gomega.Equal(wantKey))
			g.Expect(req.GetIfNotExists()).To(gomega.BeFalse())
			return pb.DictUpdateResponse_builder{Created: true}.Build(), nil
		},
	)
	created, err := d.Put(ctx, "hello", "world", nil)
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(created).To(gomega.BeTrue())

	// Get "hello" -> "world".
	grpcmock.HandleUnary(mock, "/DictGet",
		func(req *pb.DictGetRequest) (*pb.DictGetResponse, error) {
			g.Expect(req.GetDictId()).To(gomega.Equal("di-put-get"))
			return pb.DictGetResponse_builder{Found: true, Value: pickleValue(t, "world")}.Build(), nil
		},
	)
	val, found, err := d.Get(ctx, "hello", nil)
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(found).To(gomega.BeTrue())
	g.Expect(val).To(gomega.Equal("world"))

	// Get missing key.
	grpcmock.HandleUnary(mock, "/DictGet",
		func(req *pb.DictGetRequest) (*pb.DictGetResponse, error) {
			return pb.DictGetResponse_builder{Found: false}.Build(), nil
		},
	)
	_, found, err = d.Get(ctx, "missing", nil)
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(found).To(gomega.BeFalse())

	g.Expect(mock.AssertExhausted()).ShouldNot(gomega.HaveOccurred())
}

func TestDictPutSkipIfExists(t *testing.T) {
	t.Parallel()
	g := gomega.NewWithT(t)
	ctx := t.Context()
	mock := newGRPCMockClient(t)
	d := mockDict(t, mock, "di-skip")

	grpcmock.HandleUnary(mock, "/DictUpdate",
		func(req *pb.DictUpdateRequest) (*pb.DictUpdateResponse, error) {
			g.Expect(req.GetIfNotExists()).To(gomega.BeTrue())
			return pb.DictUpdateResponse_builder{Created: false}.Build(), nil
		},
	)
	created, err := d.Put(ctx, "key", "second", &modal.DictPutParams{SkipIfExists: true})
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(created).To(gomega.BeFalse())
	g.Expect(mock.AssertExhausted()).ShouldNot(gomega.HaveOccurred())
}

func TestDictContains(t *testing.T) {
	t.Parallel()
	g := gomega.NewWithT(t)
	ctx := t.Context()
	mock := newGRPCMockClient(t)
	d := mockDict(t, mock, "di-contains")

	grpcmock.HandleUnary(mock, "/DictContains",
		func(req *pb.DictContainsRequest) (*pb.DictContainsResponse, error) {
			return pb.DictContainsResponse_builder{Found: true}.Build(), nil
		},
	)
	found, err := d.Contains(ctx, "exists", nil)
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(found).To(gomega.BeTrue())

	grpcmock.HandleUnary(mock, "/DictContains",
		func(req *pb.DictContainsRequest) (*pb.DictContainsResponse, error) {
			return pb.DictContainsResponse_builder{Found: false}.Build(), nil
		},
	)
	found, err = d.Contains(ctx, "nope", nil)
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(found).To(gomega.BeFalse())
	g.Expect(mock.AssertExhausted()).ShouldNot(gomega.HaveOccurred())
}

func TestDictLen(t *testing.T) {
	t.Parallel()
	g := gomega.NewWithT(t)
	ctx := t.Context()
	mock := newGRPCMockClient(t)
	d := mockDict(t, mock, "di-len")

	grpcmock.HandleUnary(mock, "/DictLen",
		func(req *pb.DictLenRequest) (*pb.DictLenResponse, error) {
			g.Expect(req.GetDictId()).To(gomega.Equal("di-len"))
			return pb.DictLenResponse_builder{Len: 3}.Build(), nil
		},
	)
	n, err := d.Len(ctx, nil)
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(n).To(gomega.Equal(3))
	g.Expect(mock.AssertExhausted()).ShouldNot(gomega.HaveOccurred())
}

func TestDictPop(t *testing.T) {
	t.Parallel()
	g := gomega.NewWithT(t)
	ctx := t.Context()
	mock := newGRPCMockClient(t)
	d := mockDict(t, mock, "di-pop")

	grpcmock.HandleUnary(mock, "/DictPop",
		func(req *pb.DictPopRequest) (*pb.DictPopResponse, error) {
			return pb.DictPopResponse_builder{Found: true, Value: pickleValue(t, "value")}.Build(), nil
		},
	)
	val, found, err := d.Pop(ctx, "key", nil)
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(found).To(gomega.BeTrue())
	g.Expect(val).To(gomega.Equal("value"))

	grpcmock.HandleUnary(mock, "/DictPop",
		func(req *pb.DictPopRequest) (*pb.DictPopResponse, error) {
			return pb.DictPopResponse_builder{Found: false}.Build(), nil
		},
	)
	_, found, err = d.Pop(ctx, "key", nil)
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(found).To(gomega.BeFalse())
	g.Expect(mock.AssertExhausted()).ShouldNot(gomega.HaveOccurred())
}

func TestDictClear(t *testing.T) {
	t.Parallel()
	g := gomega.NewWithT(t)
	ctx := t.Context()
	mock := newGRPCMockClient(t)
	d := mockDict(t, mock, "di-clear")

	grpcmock.HandleUnary(mock, "/DictClear",
		func(req *pb.DictClearRequest) (*emptypb.Empty, error) {
			g.Expect(req.GetDictId()).To(gomega.Equal("di-clear"))
			return &emptypb.Empty{}, nil
		},
	)
	err := d.Clear(ctx, nil)
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(mock.AssertExhausted()).ShouldNot(gomega.HaveOccurred())
}

func TestDictUpdate(t *testing.T) {
	t.Parallel()
	g := gomega.NewWithT(t)
	ctx := t.Context()
	mock := newGRPCMockClient(t)
	d := mockDict(t, mock, "di-update")

	grpcmock.HandleUnary(mock, "/DictUpdate",
		func(req *pb.DictUpdateRequest) (*pb.DictUpdateResponse, error) {
			g.Expect(req.GetUpdates()).To(gomega.HaveLen(2))
			return pb.DictUpdateResponse_builder{}.Build(), nil
		},
	)
	err := d.Update(ctx, map[any]any{"x": 1, "y": 2}, nil)
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(mock.AssertExhausted()).ShouldNot(gomega.HaveOccurred())
}

func TestDictDeleteSuccess(t *testing.T) {
	t.Parallel()
	g := gomega.NewWithT(t)
	ctx := t.Context()
	mock := newGRPCMockClient(t)

	grpcmock.HandleUnary(mock, "/DictGetOrCreate",
		func(req *pb.DictGetOrCreateRequest) (*pb.DictGetOrCreateResponse, error) {
			return pb.DictGetOrCreateResponse_builder{DictId: "di-del"}.Build(), nil
		},
	)
	grpcmock.HandleUnary(mock, "/DictDelete",
		func(req *pb.DictDeleteRequest) (*emptypb.Empty, error) {
			g.Expect(req.GetDictId()).To(gomega.Equal("di-del"))
			return &emptypb.Empty{}, nil
		},
	)
	err := mock.Dicts.Delete(ctx, "test-dict", nil)
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(mock.AssertExhausted()).ShouldNot(gomega.HaveOccurred())
}

func TestDictDeleteWithAllowMissing(t *testing.T) {
	t.Parallel()
	g := gomega.NewWithT(t)
	ctx := t.Context()
	mock := newGRPCMockClient(t)

	grpcmock.HandleUnary(mock, "/DictGetOrCreate",
		func(req *pb.DictGetOrCreateRequest) (*pb.DictGetOrCreateResponse, error) {
			return nil, modal.NotFoundError{Exception: "Dict 'missing' not found"}
		},
	)
	err := mock.Dicts.Delete(ctx, "missing", &modal.DictDeleteParams{AllowMissing: true})
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	g.Expect(mock.AssertExhausted()).ShouldNot(gomega.HaveOccurred())
}
