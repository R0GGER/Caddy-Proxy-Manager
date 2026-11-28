package web

import (
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestNewPager(t *testing.T) {
	for _, tc := range []struct {
		query                   string
		total                   int
		page, prev, next, first int
		last                    int
		links                   []int
	}{
		{"", 0, 1, 0, 0, 1, 0, []int{1}},
		{"", 50, 1, 0, 2, 1, 10, []int{1, 2, 0, 5}},
		{"?page=3", 50, 3, 2, 4, 21, 30, []int{1, 2, 3, 4, 5}},
		{"?page=5", 45, 5, 4, 0, 41, 45, []int{1, 0, 4, 5}},
		{"?page=99", 25, 3, 2, 0, 21, 25, []int{1, 2, 3}},
		{"?page=x", 25, 1, 0, 2, 1, 10, []int{1, 2, 3}},
	} {
		p := newPager(httptest.NewRequest("GET", "/global/history"+tc.query, nil), tc.total, 10)
		if p.Page != tc.page || p.Prev != tc.prev || p.Next != tc.next || p.First != tc.first || p.Last != tc.last || !reflect.DeepEqual(p.Links, tc.links) {
			t.Errorf("%q total %d: got %+v", tc.query, tc.total, p)
		}
	}
}
