package secondclass

// 管理端公共缓存清理。
//
// ## 为什么需要它
//
// 公共类 dataType（shared=true，如学分规则 / 二课字典）的缓存键是
// `public:<dataType>`，全校共享一份。普通失效端点遇到公共类一律拒绝
// （ErrPublicCacheReadOnly），否则任一学生都能清空全校缓存。
//
// 于是公共缓存此前只能「等新鲜度窗口自然过期」或「运维直接删 Redis 键」。
// 教务域早有 `DELETE /admin/jiaowu/public-cache/:dataType`，本域补上同一条：
// 管理端主动清一次，改完上游数据/换 schema 后能立刻生效。

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

// RegisterAdmin 挂载二课公共缓存的管理端清理端点。
//
// 调用方负责把它挂到已套 ScopeAdmin 的 adminGroup 上。
func RegisterAdmin(r gin.IRouter, svc *Service) {
	r.DELETE("/admin/secondclass/public-cache/:dataType", adminInvalidatePublicCacheHandler(svc))
}

// adminInvalidatePublicCacheHandler 清理一条公共缓存。
//
// 参数：路径 :dataType（受控词表）+ 与普通端点相同的 query 参数（带参的公共类型
// 如 actMemberList 按 actId 分键，必须传同样的参数才能定位）。
func adminInvalidatePublicCacheHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		dt, ok := dataTypeFromPath(c)
		if !ok {
			return
		}
		// 只允许公共类：私有类有普通端点（每个用户清自己的）。
		// 允许管理端删私有缓存需要指定 userID，语义上没必要（那是用户自己的操作）。
		if !dt.IsShared() {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: "not_shared", Message: "该类型不是公共服务，请用普通失效端点",
			})
			return
		}
		params, ok := cacheQueryParams(c, dt)
		if !ok {
			return
		}
		if err := svc.InvalidatePublicCache(c.Request.Context(), dt, params); err != nil {
			if errors.Is(err, ErrNotSharedDataType) {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: "not_shared", Message: "该类型不是公共服务，请用普通失效端点",
				})
				return
			}
			c.JSON(http.StatusInternalServerError, errorResponse{
				Code: "internal_error", Message: "失效失败",
			})
			return
		}
		c.JSON(http.StatusOK, gin.H{"invalidated": true, "dataType": string(dt)})
	}
}
