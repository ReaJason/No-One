package app

import "noone/internal/dotnetgen"

func (s *Service) DotNetGenCatalog() dotnetgen.CatalogResponse {
	return dotnetgen.Catalog()
}
