package testutil

import (
	"context"
	"errors"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"

	// Web supplies captured evidence without making network requests in tests.
	domid "github.com/AcSunday/cocogem/internal/domain/id"
)

type Web struct{}

func (Web) SearchEnabled() bool { return true }

func (Web) Fetch(_ context.Context, url string) (domconv.Source, error) {
	for _, source := range Sources {
		if url == source {
			return domconv.Source{Kind: "web", Title: "测试资料", URL: url, Content: "测试样例：稳定身份、有限协作与证据核对。测试内容不能证明真实模型效果。", CapturedAt: domid.Now()}, nil
		}
	}
	return domconv.Source{}, errors.New("unexpected test source")
}

func (web Web) Search(ctx context.Context, _ string) ([]domconv.Source, error) {
	source, err := web.Fetch(ctx, Sources[0])
	if err != nil {
		return nil, err
	}
	source.Kind = "search_snippet"
	return []domconv.Source{source}, nil
}
