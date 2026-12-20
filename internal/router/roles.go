package router

import "reet/backend/internal/model"

// Which staff roles reach which admin area. super_admin is in every list.
var (
	rolesSuper     = []string{model.RoleSuperAdmin}
	rolesManagers  = []string{model.RoleSuperAdmin, model.RoleStoreManager}
	rolesOrders    = []string{model.RoleSuperAdmin, model.RoleStoreManager, model.RoleOrderOps}
	rolesCatalog   = []string{model.RoleSuperAdmin, model.RoleStoreManager, model.RoleCatalogManager}
	rolesCustomers = []string{model.RoleSuperAdmin, model.RoleStoreManager, model.RoleOrderOps}
)
