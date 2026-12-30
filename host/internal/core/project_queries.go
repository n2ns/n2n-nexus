package core

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"nexus/host/internal/api"
	"nexus/host/internal/store"
)

// ---------------------------------------------------------------------------
// search_projects

type searchArgs struct {
	Query string `json:"query"`
	Limit int    `json:"limit"`
}

type searchResult struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (c projectTools) searchProjects(call api.Call, a searchArgs) (any, error) {
	q := strings.ToLower(a.Query)
	results := []searchResult{}
	err := c.tx(call, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, name, description FROM projects ORDER BY position`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() && len(results) < a.Limit {
			var r searchResult
			if err := rows.Scan(&r.ID, &r.Name, &r.Description); err != nil {
				return err
			}
			if strings.Contains(strings.ToLower(r.ID), q) || strings.Contains(strings.ToLower(r.Name), q) ||
				strings.Contains(strings.ToLower(r.Description), q) {
				if r.Name == "" {
					r.Name = r.ID
				}
				results = append(results, r)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"query": a.Query, "count": len(results), "results": results}, nil
}

// ---------------------------------------------------------------------------
// get_global_topology

type topologyArgs struct {
	ProjectID string `json:"projectId"`
}

type topologyNode struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Summary    string `json:"summary"`
	LastActive string `json:"lastActive"`
}

type topologyEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

func (c projectTools) getGlobalTopology(call api.Call, a topologyArgs) (any, error) {
	var nodes []topologyNode
	var edges []topologyEdge
	err := c.tx(call, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, name, description, last_active FROM projects ORDER BY position`)
		nodes, err = store.Append(nodes, rows, err, func(rows *sql.Rows) (topologyNode, error) {
			var n topologyNode
			err := rows.Scan(&n.ID, &n.Name, &n.Summary, &n.LastActive)
			if n.Name == "" {
				n.Name = n.ID
			}
			n.LastActive = store.Local(n.LastActive)
			return n, err
		})
		if err != nil {
			return err
		}
		// Edges to projects that do not exist are left out.
		rows, err = tx.Query(`
			SELECT r.project_id, r.target_id, r.type FROM project_relations r
			JOIN projects p ON p.id = r.project_id
			WHERE EXISTS (SELECT 1 FROM projects t WHERE t.id = r.target_id)
			ORDER BY p.position, r.position`)
		edges, err = store.Append(edges, rows, err, func(rows *sql.Rows) (topologyEdge, error) {
			var e topologyEdge
			return e, rows.Scan(&e.From, &e.To, &e.Type)
		})
		return err
	})
	if err != nil {
		return nil, err
	}

	if a.ProjectID == "" {
		projects := map[string]topologyNode{}
		for _, n := range nodes {
			projects[n.ID] = n
		}
		return map[string]any{
			"mode":     "list",
			"summary":  map[string]any{"totalProjects": len(nodes), "totalEdges": len(edges)},
			"projects": projects,
		}, nil
	}

	known := false
	for _, n := range nodes {
		known = known || n.ID == a.ProjectID
	}
	if !known {
		return nil, notFoundProject(a.ProjectID)
	}
	// Everything reachable from the project along outgoing edges.
	visited := map[string]bool{}
	queue := []string{a.ProjectID}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if visited[current] {
			continue
		}
		visited[current] = true
		for _, e := range edges {
			if e.From == current && !visited[e.To] {
				queue = append(queue, e.To)
			}
		}
	}
	focusedNodes, focusedEdges := []topologyNode{}, []topologyEdge{}
	for _, n := range nodes {
		if visited[n.ID] {
			focusedNodes = append(focusedNodes, n)
		}
	}
	for _, e := range edges {
		if visited[e.From] && visited[e.To] {
			focusedEdges = append(focusedEdges, e)
		}
	}
	return map[string]any{"mode": "focused", "nodes": focusedNodes, "edges": focusedEdges}, nil
}

// ---------------------------------------------------------------------------
// get_project

type getProjectArgs struct {
	ProjectID   string `json:"projectId"`
	IncludeDocs bool   `json:"includeDocs"`
}

func (c projectTools) getProject(call api.Call, a getProjectArgs) (any, error) {
	var m manifestOut
	var docs string
	err := c.tx(call, func(tx *sql.Tx) error {
		var techStack, endpoints, apiSpec string
		var bill, deps, gateway, versions, tier sql.NullString
		err := tx.QueryRow(`
			SELECT id, name, description, tech_stack, last_updated, repository_url, local_path, endpoints, api_spec,
				billing, api_dependencies, gateway_compatibility, api_versions, feature_tier, internal_docs
			FROM projects WHERE id = ?`, a.ProjectID).Scan(
			&m.ID, &m.Name, &m.Description, &techStack, &m.LastUpdated, &m.RepositoryURL, &m.LocalPath, &endpoints, &apiSpec,
			&bill, &deps, &gateway, &versions, &tier, &docs)
		if errors.Is(err, sql.ErrNoRows) {
			return notFoundProject(a.ProjectID)
		}
		if err != nil {
			return err
		}
		if m.Name == "" {
			m.Name = m.ID
		}
		m.LastUpdated = store.Local(m.LastUpdated)
		m.TechStack, m.Endpoints, m.APISpec = json.RawMessage(techStack), json.RawMessage(endpoints), json.RawMessage(apiSpec)
		if bill.Valid {
			m.Billing = json.RawMessage(bill.String)
		}
		if deps.Valid {
			m.APIDependencies = json.RawMessage(deps.String)
		}
		if versions.Valid {
			m.APIVersions = json.RawMessage(versions.String)
		}
		if gateway.Valid {
			m.GatewayCompatibility = &gateway.String
		}
		if tier.Valid {
			m.FeatureTier = &tier.String
		}
		m.Relations, err = readRelations(tx, a.ProjectID)
		return err
	})
	if err != nil {
		return nil, err
	}
	if a.IncludeDocs {
		return map[string]any{"manifest": m, "internalDocs": docs}, nil
	}
	return map[string]any{"manifest": m}, nil
}
