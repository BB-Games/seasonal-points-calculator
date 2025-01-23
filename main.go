package main

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "time/tzdata"

	"github.com/go-co-op/gocron/v2"
	_ "github.com/go-sql-driver/mysql"

	tutils "github.com/TeddiO/tUtils"
)

var (
	scoring            = [10]int{12, 10, 8, 7, 6, 5, 4, 3, 2, 1}
	playerSeasonPoints = make(map[int]int)
	mysqlUsername      string
	mysqlPassword      string
	mysqlHost          string
	mysqlSchema        string
	apiKey             string
)

const (
	getMapIDsQuery            = "SELECT map_id FROM surf_timetrial_maps WHERE ( season_exclude_end_time IS NULL OR season_exclude_end_time < NOW() ) AND lastplayed >= ?;"
	cleanupPointsCalcQuery    = "DELETE FROM surf_timetrial_points WHERE calc_id = ?;"
	getSeasonCalcQuery        = "CALL SURF_GetTimeTrialSeasonCalcInfo(?, ?, ?);"
	getTimeTrialSettings      = "CALL SURF_GetTimeTrialSettings( ? , INET_ATON(?), ? , ?);"
	calculateSeasonMapTimes   = "SELECT surf_timetrial_times.account_id, MIN( time_record ) AS time_record, gamename, steamid64 FROM surf_timetrial_times INNER JOIN users ON surf_timetrial_times.account_id = users.account_id WHERE map_id = ? AND hidden = 0 AND season_excluded = 0 AND surf_timetrial_times.season_id = ? AND time_datetime >= ? AND time_datetime < ? GROUP BY surf_timetrial_times.account_id ORDER BY time_record LIMIT 10;"
	insertCalculatedMapPoints = "INSERT INTO surf_timetrial_points (account_id, calc_id, points_num) VALUES"
	updateCalcCompleted       = "UPDATE surf_timetrial_points_calc SET calc_completed_bool = 1 WHERE calc_id = ?;"
	cacheKey                  = "surf-seasonal-points"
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
	if tutils.GetDockerSecret("SEASONAL_CALC_MYSQL_HOST") != "" {
		mysqlHost = tutils.GetDockerSecret("SEASONAL_CALC_MYSQL_HOST")
	} else {
		mysqlHost = tutils.GetEnvVar("SEACALC_DB_HOST", "localhost")
	}

	if tutils.GetDockerSecret("SEASONAL_CALC_MYSQL_USER") != "" {
		mysqlUsername = tutils.GetDockerSecret("SEASONAL_CALC_MYSQL_USER")
	} else {
		mysqlUsername = tutils.GetEnvVar("SEACALC_DB_USER", "")
	}

	if tutils.GetDockerSecret("SEASONAL_CALC_MYSQL_PASS") != "" {
		mysqlPassword = tutils.GetDockerSecret("SEASONAL_CALC_MYSQL_PASS")
	} else {
		mysqlPassword = tutils.GetEnvVar("SEACALC_DB_PASS", "")
	}

	if tutils.GetDockerSecret("SEASONAL_CALC_MYSQL_SCHEMA") != "" {
		mysqlSchema = tutils.GetDockerSecret("SEASONAL_CALC_MYSQL_SCHEMA")
	} else {
		mysqlSchema = tutils.GetEnvVar("SEACALC_DB_SCHEMA", "")
	}

	if tutils.GetDockerSecret("SEASONAL_CALC_API_KEY") != "" {
		apiKey = tutils.GetDockerSecret("SEASONAL_CALC_API_KEY")
	} else {
		apiKey = tutils.GetEnvVar("SEACALC_API_KEY", "")
	}

	if len(os.Args) > 1 && os.Args[1] == "--runnow" || tutils.Tobool(tutils.GetEnvVar("SEACALC_RUN_NOW", "false")) {
		ExecuteSeasonalCalculation()
	} else {
		fmt.Println("Running in cron mode")

		go func() {
			envSchedule := tutils.GetEnvVar("SEACALC_CRON", "0 0 * * *")
			cronScheduler, _ := gocron.NewScheduler()

			_, err := cronScheduler.NewJob(gocron.CronJob(
				envSchedule, false), gocron.NewTask(
				ExecuteSeasonalCalculation,
			))

			if err != nil {
				log.Fatalf("Error setting up cron job: %v", err)
			}

			cronScheduler.Start()
		}()

		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)

		// Block until a signal is received
		select {
		case <-sig:
			fmt.Println("Shutting down gracefully")
		}

	}

}

func ExecuteSeasonalCalculation() {
	fmt.Printf("Calculation attempted at: %s\n", time.Now().Format(time.RFC3339))

	// Reset the map
	playerSeasonPoints = make(map[int]int)

	db := tutils.CreateMySQLDatabaseInstance(mysqlHost, mysqlUsername, mysqlPassword, mysqlSchema, "tcp", "tls=skip-verify&parseTime=true")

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

	// fmt.Println(pointCalcInfo)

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
	// fmt.Println(endOfPlay)

	for _, theMapID := range maps {
		rows, err := db.Query(calculateSeasonMapTimes, theMapID, ttInfo.SeasonID, ttInfo.SeasonStartDate, endOfPlay)
		if err != nil {
			log.Fatalf("Error fetching map times: %v", err)

		}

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
	if tutils.Tobool(tutils.GetEnvVar("SEACALC_DEBUG_SCORES", "false")) {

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
	}

	// Going to add this safety check here just in case, because if the calc exists, lets not go overriding.
	if pointCalcInfo.CalcCompletedBool == 1 {
		fmt.Println("Calc already completed, skipping")
		fmt.Printf("Ended at: %s\n", time.Now().Format(time.RFC3339))
		return
	}

	// Delete any potential calc records that could exist (e.g. if we crashed and never completed)
	_, err = db.Exec(cleanupPointsCalcQuery, pointCalcInfo.CalcID)
	if err != nil {
		log.Fatalf("Error cleaning up points calc: %v", err)
	}

	if len(playerSeasonPoints) > 0 {
		insertValues := make([]interface{}, 0, len(playerSeasonPoints)*3)
		valuePlaceholders := []string{}

		for accountID, points := range playerSeasonPoints {
			valuePlaceholders = append(valuePlaceholders, "(?,?,?)")
			insertValues = append(insertValues, accountID, pointCalcInfo.CalcID, points)
		}

		webhookURL := tutils.GetEnvVar("SEACALC_DISCORD_WEBHOOK_URL", "")

		actualInsertQuery := insertCalculatedMapPoints + " " + strings.Join(valuePlaceholders, ",") + ";"
		_, err := db.Query(actualInsertQuery, insertValues...)
		if err != nil {
			log.Fatalf("Error inserting calculated points: %v", err)
			if webhookURL != "" {
				payload := strings.NewReader(fmt.Sprintf(`{"content": "Error inserting calculated points: %s"}`, err.Error()))
				_, httpErr := http.Post(webhookURL, "application/json", payload)
				if httpErr != nil {
					log.Printf("Error sending webhook message: %v", httpErr)
				}
			}
		}

		_, err = db.Exec(updateCalcCompleted, pointCalcInfo.CalcID)
		if err != nil {
			log.Fatalf("Error updating calc completed: %v", err)
		}

		if webhookURL != "" {
			payload := strings.NewReader(fmt.Sprintf(`{"content": "Seasonal calculation completed for *%s* with *%d* players"}`, ttInfo.SeasonName, len(playerSeasonPoints)))
			_, httpErr := http.Post(webhookURL, "application/json", payload)
			if httpErr != nil {
				log.Printf("Error sending webhook message: %v", httpErr)
			}
		}
		db.Close()

		DeleteSurfSeasonalCache()
		fmt.Printf("Finished at: %s\n", time.Now().Format(time.RFC3339))
	}

}

func DeleteSurfSeasonalCache() {
	if apiKey == "" {
		log.Fatalf("API Key not set, cannot delete cache key")
	}

	deleteCacheURL := fmt.Sprintf("https://bbservers.dev/v2/deletecachekey?keys=%s", cacheKey)

	req, err := http.NewRequest("DELETE", deleteCacheURL, nil)
	if err != nil {
		log.Fatalf("Error creating HTTP request: %v", err)
	}

	req.Header.Set("apiKey", apiKey)

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		log.Fatalf("Error sending HTTP request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("DeleteCacheKey failed with code: %d", resp.StatusCode)
	}
}
