package miaoda

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"

	"app-deployment-platform/internal/deployment/domain"
)

type appSourceCursor struct {
	Token string `json:"token,omitempty"`
	Done  bool   `json:"done,omitempty"`
}

type appListCursor struct {
	Profile string             `json:"profile"`
	Keyword string             `json:"keyword"`
	Type    string             `json:"type"`
	Sources [2]appSourceCursor `json:"sources"`
	Seen    []string           `json:"seen"`
}

func (c *Client) ListApps(ctx context.Context, profile, keyword, cursor, appType string) (AppList, error) {
	state := appListCursor{Profile: profile, Keyword: keyword, Type: appType}
	// 分页状态只允许在同一账号、关键词和应用类型下继续使用。
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || json.Unmarshal(raw, &state) != nil ||
			state.Profile != profile || state.Keyword != keyword || state.Type != appType {
			return AppList{}, errors.New("应用分页已失效，请重新搜索")
		}
	}
	ownerships := [2]string{"mine", "shared"}
	var pages [2]AppList
	var failures [2]error
	var group sync.WaitGroup
	// 两个来源独立分页，并行查询以缩短等待时间。
	for index, ownership := range ownerships {
		if state.Sources[index].Done {
			continue
		}
		group.Add(1)
		go func(index int, ownership string) {
			defer group.Done()
			pages[index], failures[index] = c.listAppsByOwnership(ctx, profile, keyword,
				state.Sources[index].Token, appType, ownership)
		}(index, ownership)
	}
	group.Wait()
	result := AppList{Items: []domain.App{}}
	seen := make(map[string]bool, len(state.Seen))
	// 保留已返回的应用 ID，避免跨来源和跨页重复显示。
	for _, id := range state.Seen {
		seen[id] = true
	}
	for index, page := range pages {
		if failures[index] != nil {
			return AppList{}, failures[index]
		}
		if state.Sources[index].Done {
			continue
		}
		next := page.NextCursor()
		// 服务端声称有下一页时，必须提供新的分页游标。
		if page.More && (next == "" || next == state.Sources[index].Token) {
			return AppList{}, errors.New("妙搭未返回有效的应用分页，请重新搜索")
		}
		state.Sources[index] = appSourceCursor{Token: next, Done: !page.More}
		for _, app := range page.Items {
			if seen[app.ID] {
				continue
			}
			seen[app.ID] = true
			state.Seen = append(state.Seen, app.ID)
			result.Items = append(result.Items, app)
		}
	}
	result.More = !state.Sources[0].Done || !state.Sources[1].Done
	// 合并游标同时保存两个来源的进度，已完成来源不再请求。
	if result.More {
		raw, err := json.Marshal(state)
		if err != nil {
			return AppList{}, err
		}
		result.Next = base64.RawURLEncoding.EncodeToString(raw)
	}
	return result, nil
}
