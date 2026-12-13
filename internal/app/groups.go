package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"noone/internal/store"
)

const (
	MaxGroupDepth      = 5
	MaxGroupNameLength = 80
)

type CreateSiteGroupInput struct {
	Name     string  `json:"name"`
	ParentID *string `json:"parent_id,omitempty"`
}

type UpdateSiteGroupInput struct {
	Name      *string `json:"name,omitempty"`
	ParentID  *string `json:"parent_id,omitempty"`
	HasParent bool    `json:"-"`
	SortOrder *int    `json:"sort_order,omitempty"`
}

type DeleteSiteGroupResult struct {
	DeletedGroupID  string   `json:"deleted_group_id"`
	DeletedGroupIDs []string `json:"deleted_group_ids"`
	MovedSitesCount int64    `json:"moved_sites_count"`
}

func (s *Service) ListSiteGroups(ctx context.Context) ([]store.SiteGroup, error) {
	return s.store.ListSiteGroups(ctx)
}

func (s *Service) GetSiteGroup(ctx context.Context, id string) (*store.SiteGroup, error) {
	return s.store.GetSiteGroup(ctx, strings.TrimSpace(id))
}

func (s *Service) GetAllGroupSiteCounts(ctx context.Context) (map[string]int, error) {
	return s.store.GetAllGroupSiteCounts(ctx)
}

func normalizeGroupName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fmt.Errorf("%w: group name is required", ErrInvalidInput)
	}
	if utf8.RuneCountInString(name) > MaxGroupNameLength {
		return "", fmt.Errorf("%w: group name must be at most %d characters", ErrInvalidInput, MaxGroupNameLength)
	}
	return name, nil
}

func normalizeParentID(raw *string) *string {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func groupParentEqual(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func computeGroupDepth(byID map[string]store.SiteGroup, groupID string) (int, error) {
	depth := 0
	seen := make(map[string]struct{})
	cur := groupID
	for cur != "" {
		if _, dup := seen[cur]; dup {
			return 0, fmt.Errorf("%w: cyclic group hierarchy detected", ErrInvalidInput)
		}
		seen[cur] = struct{}{}
		g, ok := byID[cur]
		if !ok {
			return 0, store.ErrNotFound
		}
		depth++
		if g.ParentID == nil {
			break
		}
		cur = *g.ParentID
	}
	return depth, nil
}

func computeSubtreeHeight(byID map[string]store.SiteGroup, rootID string) int {
	children := make(map[string][]string)
	for _, g := range byID {
		if g.ParentID != nil {
			children[*g.ParentID] = append(children[*g.ParentID], g.ID)
		}
	}
	var walk func(id string, visited map[string]bool) int
	walk = func(id string, visited map[string]bool) int {
		if visited[id] {
			return 0
		}
		visited[id] = true
		maxChild := 0
		for _, cid := range children[id] {
			h := walk(cid, visited)
			if h > maxChild {
				maxChild = h
			}
		}
		return 1 + maxChild
	}
	return walk(rootID, make(map[string]bool))
}

func (s *Service) resolveSiteGroupID(ctx context.Context, raw string) (string, error) {
	gid := strings.TrimSpace(raw)
	if gid == "" {
		return store.DefaultGroupID, nil
	}
	if _, err := s.store.GetSiteGroup(ctx, gid); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", fmt.Errorf("%w: group %q does not exist", ErrInvalidInput, gid)
		}
		return "", err
	}
	return gid, nil
}

func (s *Service) CreateSiteGroup(ctx context.Context, in CreateSiteGroupInput) (*store.SiteGroup, error) {
	name, err := normalizeGroupName(in.Name)
	if err != nil {
		return nil, err
	}
	parentID := normalizeParentID(in.ParentID)

	groups, err := s.store.ListSiteGroups(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]store.SiteGroup, len(groups))
	for _, g := range groups {
		byID[g.ID] = g
	}

	if parentID != nil {
		if *parentID == store.DefaultGroupID {
			return nil, fmt.Errorf("%w: default group cannot contain subgroups", ErrInvalidInput)
		}
		parent, ok := byID[*parentID]
		if !ok {
			return nil, fmt.Errorf("%w: parent group %q not found", ErrInvalidInput, *parentID)
		}
		if parent.IsDefault {
			return nil, fmt.Errorf("%w: default group cannot contain subgroups", ErrInvalidInput)
		}
		parentDepth, err := computeGroupDepth(byID, parent.ID)
		if err != nil {
			return nil, err
		}
		if parentDepth+1 > MaxGroupDepth {
			return nil, fmt.Errorf("%w: maximum group nesting depth is %d", ErrInvalidInput, MaxGroupDepth)
		}
	}

	for _, existing := range groups {
		if groupParentEqual(existing.ParentID, parentID) && strings.EqualFold(existing.Name, name) {
			return nil, fmt.Errorf("%w: a group named %q already exists at this level", store.ErrConflict, name)
		}
	}

	grp := store.SiteGroup{
		ID:        newID("grp"),
		Name:      name,
		ParentID:  parentID,
		SortOrder: 0,
		IsDefault: false,
		CreatedAt: nowRFC3339(),
	}
	if err := s.store.CreateSiteGroup(ctx, grp); err != nil {
		return nil, err
	}
	s.logActivity(ctx, AdminActor(), "group.create", "", grp.ID, "allow", "ok")
	return &grp, nil
}

func (s *Service) UpdateSiteGroup(ctx context.Context, id string, in UpdateSiteGroupInput) (*store.SiteGroup, error) {
	id = strings.TrimSpace(id)
	groups, err := s.store.ListSiteGroups(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]store.SiteGroup, len(groups))
	for _, g := range groups {
		byID[g.ID] = g
	}
	target, ok := byID[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if target.IsDefault || target.ID == store.DefaultGroupID {
		return nil, fmt.Errorf("%w: default group cannot be modified", ErrInvalidInput)
	}

	if in.Name != nil {
		name, err := normalizeGroupName(*in.Name)
		if err != nil {
			return nil, err
		}
		target.Name = name
	}

	if in.HasParent {
		nextParent := normalizeParentID(in.ParentID)
		if nextParent != nil {
			if *nextParent == target.ID {
				return nil, fmt.Errorf("%w: group cannot be its own parent", ErrInvalidInput)
			}
			if *nextParent == store.DefaultGroupID {
				return nil, fmt.Errorf("%w: default group cannot contain subgroups", ErrInvalidInput)
			}
			parent, exists := byID[*nextParent]
			if !exists {
				return nil, fmt.Errorf("%w: parent group %q not found", ErrInvalidInput, *nextParent)
			}
			if parent.IsDefault {
				return nil, fmt.Errorf("%w: default group cannot contain subgroups", ErrInvalidInput)
			}
			// Cycle check: walk up from nextParent to root
			cur := parent.ID
			for cur != "" {
				if cur == target.ID {
					return nil, fmt.Errorf("%w: cannot move group into its own descendant", ErrInvalidInput)
				}
				g, ok := byID[cur]
				if !ok || g.ParentID == nil {
					break
				}
				cur = *g.ParentID
			}
			parentDepth, err := computeGroupDepth(byID, parent.ID)
			if err != nil {
				return nil, err
			}
			subtreeHeight := computeSubtreeHeight(byID, target.ID)
			if parentDepth+subtreeHeight > MaxGroupDepth {
				return nil, fmt.Errorf("%w: maximum group nesting depth is %d", ErrInvalidInput, MaxGroupDepth)
			}
		}
		target.ParentID = nextParent
	}

	if in.SortOrder != nil {
		target.SortOrder = *in.SortOrder
	}

	for _, existing := range groups {
		if existing.ID == target.ID {
			continue
		}
		if groupParentEqual(existing.ParentID, target.ParentID) && strings.EqualFold(existing.Name, target.Name) {
			return nil, fmt.Errorf("%w: a group named %q already exists at this level", store.ErrConflict, target.Name)
		}
	}

	if err := s.store.UpdateSiteGroup(ctx, target); err != nil {
		return nil, err
	}
	s.logActivity(ctx, AdminActor(), "group.update", "", target.ID, "allow", "ok")
	return s.store.GetSiteGroup(ctx, target.ID)
}

func (s *Service) DeleteSiteGroup(ctx context.Context, id string) (*DeleteSiteGroupResult, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("%w: group id is required", ErrInvalidInput)
	}
	if id == store.DefaultGroupID {
		return nil, fmt.Errorf("%w: default group cannot be deleted", ErrInvalidInput)
	}
	deletedIDs, movedSites, err := s.store.DeleteSiteGroupCascade(ctx, id)
	if err != nil {
		return nil, err
	}
	s.logActivity(ctx, AdminActor(), "group.delete", "", id, "allow", "ok")
	return &DeleteSiteGroupResult{
		DeletedGroupID:  id,
		DeletedGroupIDs: deletedIDs,
		MovedSitesCount: movedSites,
	}, nil
}
