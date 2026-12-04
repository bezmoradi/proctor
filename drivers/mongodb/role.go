package mongodb

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/bezmoradi/proctor/protocol"
)

const codeUnauthorized = 13

var collectionReads = map[string]bool{"find": true, "collStats": true, "listIndexes": true}

var databaseReads = map[string]bool{"listCollections": true, "dbStats": true}

type status struct {
	AuthInfo struct {
		Users []struct {
			User string `bson:"user"`
			DB   string `bson:"db"`
		} `bson:"authenticatedUsers"`
		Privileges []struct {
			Resource bson.M   `bson:"resource"`
			Actions  []string `bson:"actions"`
		} `bson:"authenticatedUserPrivileges"`
	} `bson:"authInfo"`
}

func (c *conn) roleProblems(ctx context.Context) (string, []string, []string, error) {
	client, err := c.open()
	if err != nil {
		return "", nil, nil, err
	}
	qctx, cancel, err := c.deadline(ctx)
	if err != nil {
		return "", nil, nil, err
	}
	defer cancel()
	var st status
	cmd := bson.D{{Key: "connectionStatus", Value: 1}, {Key: "showPrivileges", Value: true}}
	if err := client.Database(c.database).RunCommand(qctx, cmd).Decode(&st); err != nil {
		return "", nil, nil, c.classify(err, "connectionStatus")
	}
	if len(st.AuthInfo.Users) == 0 {
		return "", nil, []string{"the connection is authenticated as no user, so the server runs without access control and nothing stops it from writing; turn on authorization and give the URI a user whose role grants only find on the declared collections"}, nil
	}
	var names []string
	for _, u := range st.AuthInfo.Users {
		names = append(names, u.User+"@"+u.DB)
	}
	declared := map[string]bool{}
	for _, coll := range c.collections {
		declared[coll] = true
	}
	var problems []string
	held := map[string]bool{}
	for _, pv := range st.AuthInfo.Privileges {
		actions := append([]string(nil), pv.Actions...)
		sort.Slice(actions, func(i, j int) bool {
			pi, pj := writesFirst[actions[i]], writesFirst[actions[j]]
			if pi != pj {
				return pi > pj
			}
			return actions[i] < actions[j]
		})
		db, dbOK := pv.Resource["db"].(string)
		coll, collOK := pv.Resource["collection"].(string)
		switch {
		case pv.Resource["cluster"] == true:
			problems = append(problems, fmt.Sprintf("the user holds %s on the cluster", list(actions)))
			continue
		case pv.Resource["anyResource"] == true:
			problems = append(problems, fmt.Sprintf("the user holds %s on every resource", list(actions)))
			continue
		case !dbOK || !collOK || len(pv.Resource) != 2:
			problems = append(problems, fmt.Sprintf("the user holds %s on %s, which the driver can't read as one database and collection", list(actions), describeRaw(pv.Resource)))
			continue
		}
		where := describe(db, coll)
		var reads, other []string
		for _, action := range actions {
			switch {
			case collectionReads[action] && db == c.database && coll != "" && declared[coll]:
				held[action] = true
			case databaseReads[action] && db == c.database && coll == "":
				held[action] = true
			case collectionReads[action] || databaseReads[action]:
				reads = append(reads, action)
			default:
				other = append(other, action)
			}
		}
		if len(other) > 0 {
			problems = append(problems, fmt.Sprintf("the user holds %s on %s", list(other), where))
		}
		if len(reads) > 0 {
			problems = append(problems, fmt.Sprintf("the user can read %s (%s), which proctor.yaml doesn't declare", where, list(reads)))
		}
	}
	if len(problems) == 0 {
		enforced, err := c.enforced(qctx, client)
		if err != nil {
			return "", nil, nil, err
		}
		if !enforced {
			problems = append(problems, "the server answered listDatabases, which the user holds no privilege for, so it doesn't enforce access control and nothing stops the connection from writing; start mongod with authorization enabled")
		}
	}
	return strings.Join(names, ", "), sortedKeys(held), problems, nil
}

func (c *conn) enforced(ctx context.Context, client *mongo.Client) (bool, error) {
	cmd := bson.D{{Key: "listDatabases", Value: 1}, {Key: "nameOnly", Value: true}, {Key: "authorizedDatabases", Value: false}}
	err := client.Database("admin").RunCommand(ctx, cmd).Err()
	var ce mongo.CommandError
	switch {
	case err == nil:
		return false, nil
	case errors.As(err, &ce) && ce.Code == codeUnauthorized:
		return true, nil
	}
	return false, c.classify(err, "listDatabases")
}

const actionsShown = 8

var writesFirst = map[string]int{
	"insert": 9, "update": 9, "remove": 9, "dropDatabase": 8, "dropCollection": 8, "createCollection": 7,
	"createIndex": 7, "dropIndex": 7, "collMod": 7, "renameCollectionSameDB": 7, "createUser": 6, "grantRole": 6,
}

func list(actions []string) string {
	if len(actions) <= actionsShown {
		return strings.Join(actions, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(actions[:actionsShown], ", "), len(actions)-actionsShown)
}

func describe(db, coll string) string {
	switch {
	case db == "" && coll == "":
		return "every collection of every database"
	case db == "":
		return fmt.Sprintf("collection %s of every database", coll)
	case coll == "":
		return fmt.Sprintf("every collection of database %s", db)
	}
	return fmt.Sprintf("%s.%s", db, coll)
}

func describeRaw(m bson.M) string {
	b, err := bson.MarshalExtJSON(m, false, false)
	if err != nil {
		return fmt.Sprint(m)
	}
	return string(b)
}

var _ protocol.PolicyEntryLister = (*Driver)(nil)
