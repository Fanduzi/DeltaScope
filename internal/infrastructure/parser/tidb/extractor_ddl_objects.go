package tidbparser

import (
	"regexp"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/pingcap/tidb/pkg/parser/ast"
)

func extractCreateView(stmt *ast.CreateViewStmt) *spec.DDL {
	return &spec.DDL{
		Operation:          spec.DDLOperationCreateView,
		Table:              &spec.Table{Schema: stmt.ViewName.Schema.L, Name: stmt.ViewName.Name.L},
		HasSelect:          stmt.Select != nil,
		UnextractedOptions: viewOptionNames(stmt),
	}
}

// viewOptionNames returns bounded names for parsed CREATE VIEW clauses the
// normalized model does not keep. The parser fills MySQL-compatible defaults
// even when clauses are omitted — DEFINER defaults to CURRENT_USER, SQL
// SECURITY to DEFINER, ALGORITHM to UNDEFINED, CHECK OPTION to CASCADED — so
// evidence only records forms that provably deviate from defaults. An
// explicitly written default (e.g. SQL SECURITY DEFINER) is semantically
// identical to the omitted form and stays out of the evidence set.
func viewOptionNames(stmt *ast.CreateViewStmt) []string {
	var names []string
	if stmt.OrReplace {
		names = append(names, "or_replace")
	}
	if len(stmt.Cols) > 0 || len(stmt.SchemaCols) > 0 {
		names = append(names, "view_columns")
	}
	if stmt.Algorithm != ast.AlgorithmUndefined {
		names = append(names, "view_algorithm")
	}
	if stmt.Definer != nil && !stmt.Definer.CurrentUser {
		names = append(names, "definer")
	}
	if stmt.Security != ast.SecurityDefiner {
		names = append(names, "sql_security")
	}
	if stmt.CheckOption == ast.CheckOptionLocal {
		names = append(names, "check_option")
	}
	return names
}

func extractCreateDatabase(stmt *ast.CreateDatabaseStmt) *spec.DDL {
	options := map[string]string{}
	var unextracted []string
	if stmt.IfNotExists {
		options["if_not_exists"] = "true"
	}
	for _, opt := range stmt.Options {
		if opt == nil {
			continue
		}
		switch opt.Tp {
		case ast.DatabaseOptionCharset:
			options["charset"] = opt.Value
		case ast.DatabaseOptionCollate:
			options["collate"] = opt.Value
		case ast.DatabaseOptionEncryption:
			options["encryption"] = opt.Value
		case ast.DatabaseOptionPlacementPolicy:
			options["placement_policy"] = opt.Value
		default:
			unextracted = append(unextracted, databaseOptionName(opt.Tp))
		}
	}
	ddl := &spec.DDL{
		Operation:          spec.DDLOperationCreateSchema,
		ObjectName:         stmt.Name.L,
		ObjectType:         "database",
		Options:            options,
		UnextractedOptions: unextracted,
	}
	if policy, ok := options["placement_policy"]; ok {
		ddl.PlacementBinding = placementBindingFromValue(policy, false)
	}
	return ddl
}

func extractDropDatabase(stmt *ast.DropDatabaseStmt) *spec.DDL {
	options := map[string]string{}
	if stmt.IfExists {
		options["if_exists"] = "true"
	}
	return &spec.DDL{
		Operation:  spec.DDLOperationDropSchema,
		ObjectName: stmt.Name.L,
		ObjectType: "database",
		Options:    options,
	}
}

func extractAlterDatabase(stmt *ast.AlterDatabaseStmt) *spec.DDL {
	options := map[string]string{}
	var unextracted []string
	for _, opt := range stmt.Options {
		if opt == nil {
			continue
		}
		switch opt.Tp {
		case ast.DatabaseOptionCharset:
			options["charset"] = opt.Value
		case ast.DatabaseOptionCollate:
			options["collate"] = opt.Value
		case ast.DatabaseOptionEncryption:
			options["encryption"] = opt.Value
		case ast.DatabaseOptionPlacementPolicy:
			options["placement_policy"] = opt.Value
		default:
			unextracted = append(unextracted, databaseOptionName(opt.Tp))
		}
	}
	ddl := &spec.DDL{
		Operation:          spec.DDLOperationAlterSchema,
		ObjectName:         stmt.Name.L,
		ObjectType:         "database",
		Options:            options,
		UnextractedOptions: unextracted,
		AlterDefaultSchema: stmt.AlterDefaultDatabase,
	}
	if policy, ok := options["placement_policy"]; ok {
		ddl.PlacementBinding = placementBindingFromValue(policy, false)
	}
	return ddl
}

// databaseOptionName maps a parsed DatabaseOption type to a stable bounded
// feature name used in unextracted-option evidence.
func databaseOptionName(tp ast.DatabaseOptionType) string {
	switch tp {
	case ast.DatabaseOptionCharset:
		return "charset"
	case ast.DatabaseOptionCollate:
		return "collate"
	case ast.DatabaseOptionEncryption:
		return "encryption"
	case ast.DatabaseOptionPlacementPolicy:
		return "placement_policy"
	case ast.DatabaseSetTiFlashReplica:
		return "tiflash_replica"
	default:
		return "unknown"
	}
}

func extractCreateProcedure(stmt *ast.ProcedureInfo) *spec.DDL {
	name := ""
	if stmt.ProcedureName != nil {
		name = stmt.ProcedureName.Name.L
	}
	ddl := &spec.DDL{
		Operation:  spec.DDLOperationCreateProcedure,
		ObjectName: name,
		ObjectType: "procedure",
	}
	if stmt.ProcedureBody != nil {
		ddl.Options = map[string]string{"has_body": "true"}
	}
	if len(stmt.ProcedureParam) > 0 {
		// Parameter lists are parsed but not modeled; bounded presence keeps
		// the statement incomplete alongside the body marker.
		ddl.UnextractedOptions = append(ddl.UnextractedOptions, "params")
	}
	return ddl
}

func extractDropProcedure(stmt *ast.DropProcedureStmt) *spec.DDL {
	decl := &spec.RoutineDeclaration{Kind: spec.RoutineKindProcedure, IfExists: stmt.IfExists}
	if stmt.ProcedureName != nil {
		decl.Name = spec.Table{Schema: stmt.ProcedureName.Schema.O, Name: stmt.ProcedureName.Name.O}
		decl.CatalogTarget = decl.Name
	}
	return &spec.DDL{
		Operation:  spec.DDLOperationDropProcedure,
		ObjectName: strings.ToLower(decl.Name.Name),
		ObjectType: "procedure",
		Routine:    decl,
	}
}

// omittedUserTargets counts parsed account targets absent from the normalized
// model: every spec beyond the retained first one, plus a retained first spec
// whose identity is the unresolved CURRENT_USER function rather than a name.
func omittedUserTargets(specs []*ast.UserSpec) int {
	if len(specs) == 0 {
		return 0
	}
	omitted := len(specs) - 1
	if first := specs[0]; first != nil && first.User != nil && first.User.CurrentUser {
		omitted++
	}
	return omitted
}

func extractCreateUser(stmt *ast.CreateUserStmt) *spec.DDL {
	if stmt.IsCreateRole {
		name := ""
		if len(stmt.Specs) > 0 && stmt.Specs[0] != nil && stmt.Specs[0].User != nil {
			name = stmt.Specs[0].User.Username
		}
		return &spec.DDL{
			Operation:          spec.DDLOperationCreateRole,
			ObjectName:         name,
			ObjectType:         "role",
			OmittedTargets:     omittedUserTargets(stmt.Specs),
			UnextractedOptions: userOptionNames(stmt.Specs, nil, false, stmt.AuthTokenOrTLSOptions, stmt.ResourceOptions, stmt.PasswordOrLockOptions, stmt.CommentOrAttributeOption, stmt.ResourceGroupNameOption),
		}
	}
	name := ""
	if len(stmt.Specs) > 0 && stmt.Specs[0] != nil && stmt.Specs[0].User != nil {
		name = stmt.Specs[0].User.Username
	}
	return &spec.DDL{
		Operation:          spec.DDLOperationCreateUser,
		ObjectName:         name,
		ObjectType:         "user",
		Options:            map[string]string{"has_auth": "true"},
		OmittedTargets:     omittedUserTargets(stmt.Specs),
		UnextractedOptions: userOptionNames(stmt.Specs, nil, false, stmt.AuthTokenOrTLSOptions, stmt.ResourceOptions, stmt.PasswordOrLockOptions, stmt.CommentOrAttributeOption, stmt.ResourceGroupNameOption),
	}
}

func extractAlterUser(stmt *ast.AlterUserStmt) *spec.DDL {
	name := ""
	if len(stmt.Specs) > 0 && stmt.Specs[0] != nil && stmt.Specs[0].User != nil {
		name = stmt.Specs[0].User.Username
	}
	omitted := omittedUserTargets(stmt.Specs)
	if len(stmt.Specs) == 0 && (stmt.CurrentAuth != nil || stmt.CurrentDualPasswordOption != 0) {
		// `ALTER USER USER()` carries its target on CurrentAuth / the
		// current-user dual-password option instead of Specs; that single
		// target is still not modeled.
		omitted = 1
	}
	return &spec.DDL{
		Operation:          spec.DDLOperationAlterUser,
		ObjectName:         name,
		ObjectType:         "user",
		Options:            map[string]string{"has_auth": "true"},
		OmittedTargets:     omitted,
		UnextractedOptions: userOptionNames(stmt.Specs, stmt.CurrentAuth, stmt.CurrentDualPasswordOption != 0, stmt.AuthTokenOrTLSOptions, stmt.ResourceOptions, stmt.PasswordOrLockOptions, stmt.CommentOrAttributeOption, stmt.ResourceGroupNameOption),
	}
}

// userOptionNames maps the parsed-but-unmodeled account clauses a CREATE/ALTER
// USER statement carries to bounded option names: per-spec IDENTIFIED auth
// clauses and dual-password flags, the statement-level current-auth clause, and
// the secondary option lists. No credential values travel downstream — only
// presence names.
func userOptionNames(specs []*ast.UserSpec, currentAuth *ast.AuthOption, currentDualPassword bool, auth []*ast.AuthTokenOrTLSOption, resource []*ast.ResourceOption, locks []*ast.PasswordOrLockOption, comment *ast.CommentOrAttributeOption, resourceGroup *ast.ResourceGroupNameOption) []string {
	names := make([]string, 0, 7)
	identified, dualPassword := currentAuth != nil, currentDualPassword
	for _, s := range specs {
		if s == nil {
			continue
		}
		if s.AuthOpt != nil {
			identified = true
		}
		if s.DualPasswordOption != 0 {
			dualPassword = true
		}
	}
	if identified {
		names = append(names, "identified")
	}
	if dualPassword {
		names = append(names, "dual_password")
	}
	if len(auth) > 0 {
		names = append(names, "auth_token_or_tls")
	}
	if len(resource) > 0 {
		names = append(names, "resource")
	}
	if len(locks) > 0 {
		names = append(names, "password_or_lock")
	}
	if comment != nil {
		names = append(names, "comment_or_attribute")
	}
	if resourceGroup != nil {
		names = append(names, "resource_group_name")
	}
	return names
}

func extractDropUser(stmt *ast.DropUserStmt) *spec.DDL {
	if stmt.IsDropRole {
		names := make([]string, 0, len(stmt.UserList))
		for _, u := range stmt.UserList {
			if u != nil {
				names = append(names, u.Username)
			}
		}
		objectName := ""
		if len(names) > 0 {
			objectName = names[0]
		}
		return &spec.DDL{
			Operation:      spec.DDLOperationDropRole,
			ObjectName:     objectName,
			ObjectType:     "role",
			OmittedTargets: len(names) - 1,
		}
	}
	names := make([]string, 0, len(stmt.UserList))
	for _, u := range stmt.UserList {
		if u != nil {
			names = append(names, u.Username)
		}
	}
	objectName := ""
	if len(names) > 0 {
		objectName = names[0]
	}
	return &spec.DDL{
		Operation:      spec.DDLOperationDropUser,
		ObjectName:     objectName,
		ObjectType:     "user",
		OmittedTargets: len(names) - 1,
	}
}

func extractGrant(stmt *ast.GrantStmt) *spec.DDL {
	options := map[string]string{}
	if len(stmt.Privs) > 0 {
		privNames := make([]string, 0, len(stmt.Privs))
		for _, p := range stmt.Privs {
			if p != nil {
				privNames = append(privNames, strings.ToLower(p.Priv.String()))
			}
		}
		if len(privNames) > 0 {
			options["privilege"] = strings.Join(privNames, ",")
		}
	}
	if stmt.Level != nil {
		switch {
		case stmt.Level.DBName != "":
			options["object_type"] = "database"
		case stmt.Level.TableName != "":
			options["object_type"] = "table"
		default:
			options["object_type"] = "global"
		}
	}
	return &spec.DDL{
		Operation:          spec.DDLOperationGrant,
		Options:            options,
		OmittedTargets:     len(stmt.Users),
		UnextractedOptions: grantOptionNames(stmt.Privs, stmt.ObjectType, stmt.AuthTokenOrTLSOptions, stmt.WithGrant),
	}
}

// grantOptionNames returns bounded names for parsed GRANT/REVOKE details the
// normalized model drops: column-level privileges, routine objects, TLS
// requirements, and WITH GRANT OPTION. Privilege names and grant levels are
// already projected into ddl.Options.
func grantOptionNames(privs []*ast.PrivElem, objectType ast.ObjectTypeType, tls []*ast.AuthTokenOrTLSOption, withGrant bool) []string {
	var names []string
	for _, p := range privs {
		if p != nil && len(p.Cols) > 0 {
			names = append(names, "column_privileges")
			break
		}
	}
	if objectType == ast.ObjectTypeFunction || objectType == ast.ObjectTypeProcedure {
		// GRANT/REVOKE ON FUNCTION|PROCEDURE binds privileges to routines —
		// TiDB has no routine surface, so coverage classifies this name as a
		// vendor boundary there and unaudited under MySQL.
		names = append(names, "routine_object")
	}
	if len(tls) > 0 {
		names = append(names, "require_tls")
	}
	if withGrant {
		names = append(names, "with_grant")
	}
	return names
}

func extractRevoke(stmt *ast.RevokeStmt) *spec.DDL {
	options := map[string]string{}
	if len(stmt.Privs) > 0 {
		privNames := make([]string, 0, len(stmt.Privs))
		for _, p := range stmt.Privs {
			if p != nil {
				privNames = append(privNames, strings.ToLower(p.Priv.String()))
			}
		}
		if len(privNames) > 0 {
			options["privilege"] = strings.Join(privNames, ",")
		}
	}
	if stmt.Level != nil {
		switch {
		case stmt.Level.DBName != "":
			options["object_type"] = "database"
		case stmt.Level.TableName != "":
			options["object_type"] = "table"
		default:
			options["object_type"] = "global"
		}
	}
	return &spec.DDL{
		Operation:          spec.DDLOperationRevoke,
		Options:            options,
		OmittedTargets:     len(stmt.Users),
		UnextractedOptions: grantOptionNames(stmt.Privs, stmt.ObjectType, nil, false),
	}
}

func extractCreateResourceGroup(stmt *ast.CreateResourceGroupStmt) *spec.DDL {
	declaration := &spec.ResourceGroupDeclaration{
		Name:        stmt.ResourceGroupName.L,
		IfNotExists: stmt.IfNotExists,
		Options:     extractResourceGroupOptions(stmt.ResourceGroupOptionList, stmt.Text()),
	}
	return &spec.DDL{
		Operation:     spec.DDLOperationCreateResourceGroup,
		ObjectName:    stmt.ResourceGroupName.L,
		ObjectType:    "resource_group",
		ResourceGroup: declaration,
	}
}

func extractAlterResourceGroup(stmt *ast.AlterResourceGroupStmt) *spec.DDL {
	declaration := &spec.ResourceGroupDeclaration{
		Name:     stmt.ResourceGroupName.L,
		IfExists: stmt.IfExists,
		Options:  extractResourceGroupOptions(stmt.ResourceGroupOptionList, stmt.Text()),
	}
	return &spec.DDL{
		Operation:     spec.DDLOperationAlterResourceGroup,
		ObjectName:    stmt.ResourceGroupName.L,
		ObjectType:    "resource_group",
		ResourceGroup: declaration,
	}
}

func extractDropResourceGroup(stmt *ast.DropResourceGroupStmt) *spec.DDL {
	return &spec.DDL{
		Operation:  spec.DDLOperationDropResourceGroup,
		ObjectName: stmt.ResourceGroupName.L,
		ObjectType: "resource_group",
		ResourceGroup: &spec.ResourceGroupDeclaration{
			Name:     stmt.ResourceGroupName.L,
			IfExists: stmt.IfExists,
		},
	}
}

// extractResourceGroupOptions preserves every parsed option in order.
// The grammar's CheckAppend guard rejects duplicate top-level kinds, so
// each kind appears at most once; a member the model cannot classify
// keeps the unrecognized marker for the coverage boundary. text is the
// raw statement SQL — the AST cannot distinguish bare BURSTABLE from the
// explicit MODERATED keyword form, so the authored spelling decides the
// fixed-version semantics.
func extractResourceGroupOptions(list []*ast.ResourceGroupOption, text string) []spec.ResourceGroupOption {
	var options []spec.ResourceGroupOption
	for _, opt := range list {
		if opt == nil {
			continue
		}
		switch opt.Tp {
		case ast.ResourceRURate:
			option := spec.ResourceGroupOption{Kind: spec.ResourceGroupOptionRURate}
			if opt.Burstable == ast.BurstableUnlimited {
				option.Unlimited = true
			} else {
				value := opt.UintValue
				option.UintValue = &value
			}
			options = append(options, option)
		case ast.ResourcePriority:
			options = append(options, spec.ResourceGroupOption{
				Kind:      spec.ResourceGroupOptionPriority,
				TextValue: ast.PriorityValueToName(opt.UintValue),
			})
		case ast.ResourceBurstable:
			options = append(options, spec.ResourceGroupOption{
				Kind:      spec.ResourceGroupOptionBurstable,
				Burstable: extractResourceGroupBurstable(opt, text),
			})
		case ast.ResourceGroupRunaway:
			options = append(options, spec.ResourceGroupOption{
				Kind:    spec.ResourceGroupOptionQueryLimit,
				Runaway: extractResourceGroupRunaway(opt.RunawayOptionList),
			})
		case ast.ResourceGroupBackground:
			options = append(options, spec.ResourceGroupOption{
				Kind:       spec.ResourceGroupOptionBackground,
				Background: &spec.ResourceGroupBackgroundDeclaration{Reset: len(opt.BackgroundOptions) == 0, Members: len(opt.BackgroundOptions)},
			})
		default:
			// Raw-mode or any Tp the grammar did not produce here:
			// recognized evidence, never silently dropped.
			options = append(options, spec.ResourceGroupOption{Kind: spec.ResourceGroupOptionUnrecognized})
		}
	}
	return options
}

// resourceGroupBurstableExplicitRE spots any authored "BURSTABLE = ..."
// spelling. Under the fixed TiDB 8.5 DirectResourceGroupOption grammar the
// only forms are bare BURSTABLE and BURSTABLE = bool — the keyword forms
// MODERATED/UNLIMITED/OFF are post-8.5 vocabulary the locked parser
// accepts but the target does not.
var resourceGroupBurstableExplicitRE = regexp.MustCompile(`(?i)\bburstable\b\s*=`)

// extractResourceGroupBurstable maps the authored spelling to the fixed
// 8.5 boolean semantics: bare BURSTABLE enables the allowance, every
// explicit keyword form stays bounded unsupported evidence. The locked
// parser's three-value AST conflates bare with =MODERATED, so the raw
// statement text is the discriminator — a keyword inside a string
// literal degrades to unsupported, never a silently claimed flag.
func extractResourceGroupBurstable(opt *ast.ResourceGroupOption, text string) spec.ResourceGroupBurstable {
	if opt.Burstable == ast.BurstableModerated && !resourceGroupBurstableExplicitRE.MatchString(text) {
		return spec.ResourceGroupBurstableEnabled
	}
	return spec.ResourceGroupBurstableUnsupportedForm
}

// extractResourceGroupRunaway models one QUERY_LIMIT clause. A nil or
// empty member list is the reset form (QUERY_LIMIT = NULL or ()); member
// values stay typed, never raw SQL.
func extractResourceGroupRunaway(list []*ast.ResourceGroupRunawayOption) *spec.ResourceGroupRunawayDeclaration {
	declaration := &spec.ResourceGroupRunawayDeclaration{Reset: len(list) == 0}
	for _, opt := range list {
		if opt == nil {
			continue
		}
		switch opt.Tp {
		case ast.RunawayRule:
			if opt.RuleOption == nil {
				continue
			}
			switch opt.RuleOption.Tp {
			case ast.RunawayRuleExecElapsed:
				declaration.Members = append(declaration.Members, spec.ResourceGroupRunawayMember{
					Kind:      spec.ResourceGroupRunawayExecElapsed,
					TextValue: opt.RuleOption.ExecElapsed,
				})
			case ast.RunawayRuleProcessedKeys:
				value := uint64(opt.RuleOption.ProcessedKeys)
				declaration.Members = append(declaration.Members, spec.ResourceGroupRunawayMember{
					Kind:      spec.ResourceGroupRunawayProcessedKeys,
					UintValue: &value,
				})
			case ast.RunawayRuleRequestUnit:
				value := uint64(opt.RuleOption.RequestUnit)
				declaration.Members = append(declaration.Members, spec.ResourceGroupRunawayMember{
					Kind:      spec.ResourceGroupRunawayRU,
					UintValue: &value,
				})
			default:
				declaration.Members = append(declaration.Members, spec.ResourceGroupRunawayMember{Kind: "unrecognized"})
			}
		case ast.RunawayAction:
			if opt.ActionOption == nil {
				continue
			}
			action := strings.ToLower(opt.ActionOption.Type.String())
			if opt.ActionOption.Type == ast.RunawayActionSwitchGroup {
				action = "switch_group:" + opt.ActionOption.SwitchGroupName.L
			}
			declaration.Members = append(declaration.Members, spec.ResourceGroupRunawayMember{
				Kind:      spec.ResourceGroupRunawayAction,
				TextValue: action,
			})
		case ast.RunawayWatch:
			if opt.WatchOption == nil {
				continue
			}
			watch := strings.ToLower(opt.WatchOption.Type.String())
			if opt.WatchOption.Duration != "" {
				watch += ":" + opt.WatchOption.Duration
			}
			declaration.Members = append(declaration.Members, spec.ResourceGroupRunawayMember{
				Kind:      spec.ResourceGroupRunawayWatch,
				TextValue: watch,
			})
		default:
			declaration.Members = append(declaration.Members, spec.ResourceGroupRunawayMember{Kind: "unrecognized"})
		}
	}
	return declaration
}

func extractCreatePlacementPolicy(stmt *ast.CreatePlacementPolicyStmt) *spec.DDL {
	ddl := &spec.DDL{
		Operation:  spec.DDLOperationCreatePlacementPolicy,
		ObjectName: stmt.PolicyName.L,
		ObjectType: "placement_policy",
	}
	options := map[string]string{}
	if stmt.IfNotExists {
		options["if_not_exists"] = "true"
	}
	if stmt.OrReplace {
		options["or_replace"] = "true"
	}
	if len(options) > 0 {
		ddl.Options = options
	}
	ddl.PlacementOptions = extractPlacementPolicyOptions(stmt.PlacementOptions)
	return ddl
}

func extractAlterPlacementPolicy(stmt *ast.AlterPlacementPolicyStmt) *spec.DDL {
	ddl := &spec.DDL{
		Operation:  spec.DDLOperationAlterPlacementPolicy,
		ObjectName: stmt.PolicyName.L,
		ObjectType: "placement_policy",
	}
	ddl.PlacementOptions = extractPlacementPolicyOptions(stmt.PlacementOptions)
	return ddl
}

func extractDropPlacementPolicy(stmt *ast.DropPlacementPolicyStmt) *spec.DDL {
	ddl := &spec.DDL{
		Operation:  spec.DDLOperationDropPlacementPolicy,
		ObjectName: stmt.PolicyName.L,
		ObjectType: "placement_policy",
	}
	if stmt.IfExists {
		ddl.Options = map[string]string{"if_exists": "true"}
	}
	return ddl
}

// extractAlterRangePlacement normalizes `ALTER RANGE <name> PLACEMENT
// POLICY = <policy|DEFAULT>`. The range scope name stays bounded in
// PlacementRange; the assignment lands in PlacementBinding (issue #99 T20).
func extractAlterRangePlacement(stmt *ast.AlterRangeStmt) *spec.DDL {
	ddl := &spec.DDL{
		Operation:      spec.DDLOperationAlterRangePlacement,
		ObjectName:     stmt.RangeName.L,
		ObjectType:     "range",
		PlacementRange: stmt.RangeName.L,
	}
	ddl.PlacementBinding = placementOptionToBinding(stmt.PlacementOption)
	return ddl
}

// placementBindingFromValue converts a parsed placement-policy option
// value into the bounded binding fact: the `= DEFAULT` unbind form
// (Default flag or the literal `default` value) carries no policy name.
func placementBindingFromValue(value string, isDefault bool) *spec.PlacementBinding {
	v := strings.ToLower(strings.TrimSpace(value))
	if isDefault || v == "" || v == "default" {
		return &spec.PlacementBinding{Default: true}
	}
	return &spec.PlacementBinding{Policy: v}
}

// placementOptionToBinding converts one AST PLACEMENT POLICY assignment
// into the bounded binding fact: a `= DEFAULT` form carries Default=true
// with no policy name, a named form carries the lower-cased policy name.
func placementOptionToBinding(opt *ast.PlacementOption) *spec.PlacementBinding {
	if opt == nil {
		return nil
	}
	value := strings.ToLower(strings.TrimSpace(opt.StrValue))
	if value == "" || value == "default" {
		return &spec.PlacementBinding{Default: true}
	}
	return &spec.PlacementBinding{Policy: value}
}

// extractPlacementPolicyOptions normalizes the authored member set of
// CREATE/ALTER PLACEMENT POLICY into bounded key names plus parsed values.
// The constraint bodies stay on the normalized statement (they are input
// facts) but findings must only ever expose the key names (issue #99 T20).
func extractPlacementPolicyOptions(options []*ast.PlacementOption) []spec.PlacementOption {
	if len(options) == 0 {
		return nil
	}
	members := make([]spec.PlacementOption, 0, len(options))
	for _, opt := range options {
		if opt == nil {
			continue
		}
		member := spec.PlacementOption{Key: placementOptionKey(opt.Tp), StrValue: opt.StrValue}
		if member.Key == "" {
			member.Key = "unknown"
		}
		if member.Key != "primary_region" && member.Key != "regions" &&
			member.Key != "constraints" && member.Key != "leader_constraints" &&
			member.Key != "follower_constraints" && member.Key != "voter_constraints" &&
			member.Key != "learner_constraints" && member.Key != "schedule" &&
			member.Key != "survival_preferences" {
			v := opt.UintValue
			member.UintValue = &v
		}
		members = append(members, member)
	}
	if len(members) == 0 {
		return nil
	}
	return members
}

// placementOptionKey maps an AST PlacementOptionType to the bounded
// lowercase member key used across the normalized model.
func placementOptionKey(tp ast.PlacementOptionType) string {
	switch tp {
	case ast.PlacementOptionPrimaryRegion:
		return "primary_region"
	case ast.PlacementOptionRegions:
		return "regions"
	case ast.PlacementOptionFollowerCount:
		return "followers"
	case ast.PlacementOptionVoterCount:
		return "voters"
	case ast.PlacementOptionLearnerCount:
		return "learners"
	case ast.PlacementOptionSchedule:
		return "schedule"
	case ast.PlacementOptionConstraints:
		return "constraints"
	case ast.PlacementOptionLeaderConstraints:
		return "leader_constraints"
	case ast.PlacementOptionFollowerConstraints:
		return "follower_constraints"
	case ast.PlacementOptionVoterConstraints:
		return "voter_constraints"
	case ast.PlacementOptionLearnerConstraints:
		return "learner_constraints"
	case ast.PlacementOptionSurvivalPreferences:
		return "survival_preferences"
	default:
		return ""
	}
}

// sequenceOptionKinds maps the parser's SequenceOptionType enum to the bounded
// spec vocabulary. Every parsed member lands here in authored order —
// duplicates included — so declaration fidelity never collapses into a map.
func sequenceOptionKind(tp ast.SequenceOptionType) spec.SequenceOptionKind {
	switch tp {
	case ast.SequenceOptionIncrementBy:
		return spec.SequenceOptionIncrementBy
	case ast.SequenceStartWith:
		return spec.SequenceOptionStartWith
	case ast.SequenceMinValue:
		return spec.SequenceOptionMinValue
	case ast.SequenceNoMinValue:
		return spec.SequenceOptionNoMinValue
	case ast.SequenceMaxValue:
		return spec.SequenceOptionMaxValue
	case ast.SequenceNoMaxValue:
		return spec.SequenceOptionNoMaxValue
	case ast.SequenceCache:
		return spec.SequenceOptionCache
	case ast.SequenceNoCache:
		return spec.SequenceOptionNoCache
	case ast.SequenceCycle:
		return spec.SequenceOptionCycle
	case ast.SequenceNoCycle:
		return spec.SequenceOptionNoCycle
	case ast.SequenceRestart:
		return spec.SequenceOptionRestart
	case ast.SequenceRestartWith:
		return spec.SequenceOptionRestartWith
	default:
		return spec.SequenceOptionUnknown
	}
}

func sequenceOptionValue(kind spec.SequenceOptionKind, intValue int64) *int64 {
	switch kind {
	case spec.SequenceOptionIncrementBy, spec.SequenceOptionStartWith,
		spec.SequenceOptionMinValue, spec.SequenceOptionMaxValue,
		spec.SequenceOptionCache, spec.SequenceOptionRestartWith:
		value := intValue
		return &value
	default:
		return nil
	}
}

func extractSequenceOptions(options []*ast.SequenceOption) []spec.SequenceOption {
	if len(options) == 0 {
		return nil
	}
	out := make([]spec.SequenceOption, 0, len(options))
	for _, opt := range options {
		if opt == nil {
			continue
		}
		kind := sequenceOptionKind(opt.Tp)
		out = append(out, spec.SequenceOption{
			Kind:  kind,
			Value: sequenceOptionValue(kind, opt.IntValue),
		})
	}
	return out
}

func extractCreateSequence(stmt *ast.CreateSequenceStmt) *spec.DDL {
	declaration := &spec.SequenceDeclaration{IfNotExists: stmt.IfNotExists}
	name := ""
	if stmt.Name != nil {
		name = stmt.Name.Name.L
		declaration.Name = name
		declaration.Schema = stmt.Name.Schema.L
	}
	declaration.Options = extractSequenceOptions(stmt.SeqOptions)
	ddl := &spec.DDL{
		Operation:  spec.DDLOperationCreateSequence,
		ObjectName: name,
		ObjectType: "sequence",
		Sequence:   declaration,
	}
	for _, opt := range stmt.TblOptions {
		if opt == nil {
			continue
		}
		// COMMENT is a bounded presence marker only — the text never enters
		// diagnostics or state. Every other shared table-option tail member
		// stays an unmodeled aspect on a sequence object.
		if opt.Tp == ast.TableOptionComment {
			declaration.CommentDeclared = true
			continue
		}
		ddl.UnextractedOptions = append(ddl.UnextractedOptions, tableOptionName(opt.Tp))
	}
	return ddl
}

func extractAlterSequence(stmt *ast.AlterSequenceStmt) *spec.DDL {
	declaration := &spec.SequenceDeclaration{IfExists: stmt.IfExists}
	name := ""
	if stmt.Name != nil {
		name = stmt.Name.Name.L
		declaration.Name = name
		declaration.Schema = stmt.Name.Schema.L
	}
	declaration.Options = extractSequenceOptions(stmt.SeqOptions)
	return &spec.DDL{
		Operation:  spec.DDLOperationAlterSequence,
		ObjectName: name,
		ObjectType: "sequence",
		Sequence:   declaration,
	}
}

func extractDropSequence(stmt *ast.DropSequenceStmt) *spec.DDL {
	declaration := &spec.SequenceDeclaration{IfExists: stmt.IfExists}
	name := ""
	if len(stmt.Sequences) > 0 && stmt.Sequences[0] != nil {
		name = stmt.Sequences[0].Name.L
		declaration.Name = name
		declaration.Schema = stmt.Sequences[0].Schema.L
	}
	// Every target identity is preserved in source order — a multi-target
	// DROP adjudicates per member, never all-or-nothing.
	for _, seq := range stmt.Sequences {
		if seq == nil {
			continue
		}
		declaration.Targets = append(declaration.Targets, spec.SequenceRef{
			Schema: seq.Schema.L,
			Name:   seq.Name.L,
		})
	}
	return &spec.DDL{
		Operation:  spec.DDLOperationDropSequence,
		ObjectName: name,
		ObjectType: "sequence",
		Sequence:   declaration,
	}
}
