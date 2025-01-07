package main

import (
	"database/sql"
	"fmt"
	"log"
	"sort"
	"strconv"
	"time"

	_ "github.com/go-sql-driver/mysql"

	tutils "github.com/TeddiO/tUtils"
)

var (
	scoring            = [10]int{12, 10, 8, 7, 6, 5, 4, 3, 2, 1}
	playerSeasonPoints = make(map[int]int)
)

const (
	getMapIDsQuery          = "SELECT map_id FROM surf_timetrial_maps WHERE ( season_exclude_end_time IS NULL OR season_exclude_end_time < NOW() ) AND lastplayed >= ?;"
	cleanupPointsCalcQuery  = "DELETE FROM surf_timetrial_points WHERE calc_id = ?;"
	getSeasonCalcQuery      = "CALL SURF_GetTimeTrialSeasonCalcInfo(?, ?, ?)"
	getTimeTrialSettings    = "CALL `bbrolepl_bbserver`.`SURF_GetTimeTrialSettings`( ? , INET_ATON(?), ? , ?);"
	calculateSeasonMapTimes = "SELECT surf_timetrial_times.account_id, MIN( time_record ) AS time_record, gamename, steamid64 FROM surf_timetrial_times INNER JOIN users ON surf_timetrial_times.account_id = users.account_id WHERE map_id = ? AND hidden = 0 AND season_excluded = 0 AND surf_timetrial_times.season_id = ? AND time_datetime >= ? AND time_datetime < ? GROUP BY surf_timetrial_times.account_id ORDER BY time_record LIMIT 10;"
)

type TimeTrialSettings struct {
	SeasonID           int
	SeasonStartDate    time.Time
	SeasonCloseDate    time.Time
	SeasonEndDate      time.Time
	SeasonName         string
	SeasonInfo         string
	MapID              int
	MapName            string
	RankExcludeTime    time.Time
	SeasonExcludeTime  time.Time
	LastPlayedOnServer sql.NullInt64
	FirstPlayedTime    sql.NullTime
	LastPlayed         sql.NullTime
	PlayedCount        int
	TelemetryHidden    int
	ValidFrom          sql.NullTime
}

type SeasonPointsCalcInfo struct {
	CalcID            int
	CalcDate          time.Time
	SeasonID          int
	CalcCompletedBool int
	LockServerID      int
}

func main() {
	db := tutils.CreateMySQLDatabaseInstance(tutils.GetEnvVar("SEACALC_DB_HOST", "localhost"), tutils.GetEnvVar("SEACALC_DB_USER", ""), tutils.GetEnvVar("SEACALC_DB_PASS", ""), tutils.GetEnvVar("SEACALC_DB_SCHEMA", ""), "tcp", "tls=skip-verify&parseTime=true")

	seasonalOpenDayEnvValue := tutils.GetEnvVar("SEACALC_SEASONAL_OPEN_DAYS", "50")
	seasonalClosedEnvValue := tutils.GetEnvVar("SEACALC_SEASONAL_OPEN_DAYS", "50")

	// Convert the above values to integers
	seasonalOpenDays, err := strconv.Atoi(seasonalOpenDayEnvValue)
	if err != nil {
		log.Fatalf("Error converting SEACALC_SEASONAL_OPEN_DAYS to integer: %v", err)
	}

	seasonalClosedDays, err := strconv.Atoi(seasonalClosedEnvValue)
	if err != nil {
		log.Fatalf("Error converting SEACALC_SEASONAL_CLOSED_DAYS to integer: %v", err)
	}

	var ttInfo TimeTrialSettings

	if err := db.QueryRow(getTimeTrialSettings, "surf_boring", "0.0.0.0", seasonalOpenDays, seasonalClosedDays).Scan(
		&ttInfo.SeasonID, &ttInfo.SeasonStartDate, &ttInfo.SeasonCloseDate, &ttInfo.SeasonEndDate, &ttInfo.SeasonName, &ttInfo.SeasonInfo, &ttInfo.MapID, &ttInfo.MapName, &ttInfo.RankExcludeTime,
		&ttInfo.SeasonExcludeTime, &ttInfo.LastPlayedOnServer, &ttInfo.FirstPlayedTime, &ttInfo.LastPlayed, &ttInfo.PlayedCount, &ttInfo.TelemetryHidden, &ttInfo.ValidFrom,
	); err != nil {
		log.Printf("Got surf err: %v", err)
		return
	}

	var pointCalcInfo SeasonPointsCalcInfo

	if err := db.QueryRow(getSeasonCalcQuery, ttInfo.SeasonID, ttInfo.SeasonCloseDate, 50).Scan(&pointCalcInfo.CalcID, &pointCalcInfo.CalcDate, &pointCalcInfo.SeasonID, &pointCalcInfo.CalcCompletedBool, &pointCalcInfo.LockServerID); err != nil {
		log.Printf("Got surf err: %v", err)
		return
	}

	fmt.Println(pointCalcInfo)

	maps := []int{}
	rows, err := db.Query(getMapIDsQuery, ttInfo.SeasonStartDate)
	if err != nil {
		log.Fatalf("Error fetching map IDs: %v", err)
	}

	for rows.Next() {
		var mapID int
		if err := rows.Scan(&mapID); err != nil {
			log.Fatalf("Error scanning map ID: %v", err)
		}
		maps = append(maps, mapID)
	}

	endOfPlay := ttInfo.SeasonCloseDate.Add(time.Hour * 23).Add(time.Minute * 59).Add(time.Second * 59)
	fmt.Println(endOfPlay)

	// Format the date so we just have the date, not the number / tz info
	for _, theMapID := range maps {
		rows, err := db.Query(calculateSeasonMapTimes, theMapID, ttInfo.SeasonID, ttInfo.SeasonStartDate, endOfPlay)
		if err != nil {
			log.Fatalf("Error fetching map times: %v", err)

		}

		// fmt.Println("map id: ", theMapID)
		var posCount = 0
		for rows.Next() {
			var accountID int
			var timeRecord float64
			var gameName string
			var steamID64 string

			if err := rows.Scan(&accountID, &timeRecord, &gameName, &steamID64); err != nil {
				log.Fatalf("Error scanning map times: %v", err)
			}
			playerSeasonPoints[accountID] += scoring[posCount]
			posCount++
		}
	}

	// As a debug, lets sort the map by points

	fmt.Println("attempting to sort...")
	type PlayerPoints struct {
		AccountID int
		Points    int
	}

	var sortedPlayerPoints []PlayerPoints

	for accountID, points := range playerSeasonPoints {
		sortedPlayerPoints = append(sortedPlayerPoints, PlayerPoints{AccountID: accountID, Points: points})
	}

	sort.Slice(sortedPlayerPoints, func(i, j int) bool {
		return sortedPlayerPoints[i].Points > sortedPlayerPoints[j].Points
	})

	fmt.Println(sortedPlayerPoints)

	// Going to add this safety check here just in case, because if the calc exists, lets not go overriding.
	if pointCalcInfo.CalcCompletedBool == 1 {
		fmt.Println("Calc already completed, skipping")
		return
	}

}
