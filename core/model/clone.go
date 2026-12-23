package model

import "legado-mygo/core/jre"

// Clone returns an independent copy of b, or nil.
func (b *Book) Clone() *Book {
	if b == nil {
		return nil
	}
	cp := &Book{
		URL:                b.URL,
		TocURL:             b.TocURL,
		Origin:             b.Origin,
		OriginName:         b.OriginName,
		Name:               b.Name,
		Author:             b.Author,
		Kind:               b.Kind,
		CustomTag:          b.CustomTag,
		CoverURL:           b.CoverURL,
		CustomCoverURL:     b.CustomCoverURL,
		Intro:              b.Intro,
		CustomIntro:        b.CustomIntro,
		Charset:            b.Charset,
		Type:               b.Type,
		Group:              b.Group,
		LatestChapterTitle: b.LatestChapterTitle,
		LatestChapterTime:  b.LatestChapterTime,
		LastCheckTime:      b.LastCheckTime,
		LastCheckCount:     b.LastCheckCount,
		TotalChapterNum:    b.TotalChapterNum,
		DurChapterTitle:    b.DurChapterTitle,
		DurChapterIndex:    b.DurChapterIndex,
		DurChapterPos:      b.DurChapterPos,
		DurChapterTime:     b.DurChapterTime,
		WordCount:          b.WordCount,
		CanUpdate:          b.CanUpdate,
		Order:              b.Order,
		OriginOrder:        b.OriginOrder,
		ReadConfig:         b.ReadConfig.Clone(),
		SyncTime:           b.SyncTime,
		Extra:              cloneObject(b.Extra),
		InfoHTML:           b.InfoHTML,
		TocHTML:            b.TocHTML,
		DownloadURLs:       append([]string(nil), b.DownloadURLs...),
	}
	cp.SetVariableJSON(b.VariableJSON())
	return cp
}

// Clone returns an independent copy of c, or nil.
func (c *Chapter) Clone() *Chapter {
	if c == nil {
		return nil
	}
	cp := &Chapter{
		URL:             c.URL,
		Title:           c.Title,
		IsVolume:        c.IsVolume,
		BaseURL:         c.BaseURL,
		BookURL:         c.BookURL,
		Index:           c.Index,
		IsVip:           c.IsVip,
		IsPay:           c.IsPay,
		ResourceURL:     c.ResourceURL,
		Tag:             c.Tag,
		WordCount:       c.WordCount,
		Start:           c.Start,
		End:             c.End,
		StartFragmentID: c.StartFragmentID,
		EndFragmentID:   c.EndFragmentID,
	}
	cp.SetVariableJSON(c.VariableJSON())
	return cp
}

// Clone returns an independent copy of c, or nil.
func (c *ReadConfig) Clone() *ReadConfig {
	if c == nil {
		return nil
	}
	cp := *c
	if c.PageAnim != nil {
		v := *c.PageAnim
		cp.PageAnim = &v
	}
	if c.UseReplaceRule != nil {
		v := *c.UseReplaceRule
		cp.UseReplaceRule = &v
	}
	cp.Extra = cloneObject(c.Extra)
	return &cp
}

func cloneObject(o *jre.Object) *jre.Object {
	if o == nil {
		return nil
	}
	cp := jre.NewObject()
	for _, k := range o.Keys() {
		v, _ := o.Get(k)
		switch x := v.(type) {
		case *jre.Object:
			v = cloneObject(x)
		case []any:
			v = cloneSlice(x)
		}
		cp.Set(k, v)
	}
	return cp
}

func cloneSlice(s []any) []any {
	cp := make([]any, len(s))
	for i, v := range s {
		switch x := v.(type) {
		case *jre.Object:
			v = cloneObject(x)
		case []any:
			v = cloneSlice(x)
		}
		cp[i] = v
	}
	return cp
}
