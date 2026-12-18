package bytid

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/ports"
)

// ----------------------------------------------------------------------------
// Deterministic development provider (used when BYTID_API_KEY is not set).
// Mirrors the live contract: returns ONLY name, DOB and gender; liveness
// sessions transition pending -> passed; face-match needs a passed session.
// ----------------------------------------------------------------------------

type devRecord struct {
	first, middle, last, dob, gender string
}

func nameRec(first, middle, last, gender string) devRecord {
	return devRecord{first: first, middle: middle, last: last, gender: gender}
}

var devNINs = map[string]devRecord{
	"11223344556": {"Babatunde", "Ifeanyi", "Adeyemi", "1988-06-14", "Male"},
	"99887766554": {"Zainab", "Halima", "Aliyu", "1991-03-22", "Female"},
	"55443322110": {"Emeka", "Chukwuma", "Okafor", "1979-11-08", "Male"},
}

type devState struct {
	mu       sync.Mutex
	sessions map[string]ports.LivenessSession
}

var dev = &devState{sessions: make(map[string]ports.LivenessSession)}

func devIdentity(cleanNIN string) (*ports.VerifiedIdentity, error) {
	if cleanNIN == "00000000000" || strings.HasPrefix(cleanNIN, "000") {
		return nil, ports.ErrIdentityNotFound
	}
	rec, ok := devNINs[cleanNIN]
	if !ok {
		nameList := []devRecord{
			nameRec("Chinedu", "Ifeanyi", "Eze", "Male"),
			nameRec("Oluwaseun", "Adeola", "Balogun", "Female"),
			nameRec("Ibrahim", "Usman", "Bello", "Male"),
			nameRec("Ngozi", "Grace", "Okeke", "Female"),
			nameRec("Damilola", "Kayode", "Ogunleye", "Male"),
			nameRec("Amina", "Halima", "Danjuma", "Female"),
			nameRec("Tariq", "Suleiman", "Khatang", "Male"),
		}
		sum := 0
		for _, c := range cleanNIN {
			sum += int(c - '0')
		}
		rec = nameList[sum%len(nameList)]
		year := 1974 + (sum % 25)
		month := (sum % 12) + 1
		day := (sum % 28) + 1
		rec.dob = fmt.Sprintf("%04d-%02d-%02d", year, month, day)
	}
	return &ports.VerifiedIdentity{
		NIN:             cleanNIN,
		FirstName:       rec.first,
		MiddleName:      rec.middle,
		LastName:        rec.last,
		FullName:        buildFullName(rec.first, rec.middle, rec.last),
		DOB:             rec.dob,
		Gender:          rec.gender,
		VerificationRef: fmt.Sprintf("BYTID-DEV-NIN-%s", cleanNIN[6:]),
	}, nil
}

func devStartLiveness(reference string) ports.LivenessSession {
	id := fmt.Sprintf("LS-DEV-%d", time.Now().UnixNano())
	sess := ports.LivenessSession{
		ID:     id,
		Status: "pending",
		URL:    "https://sandbox.bytid.com/liveness/" + id,
	}
	dev.mu.Lock()
	dev.sessions[id] = sess
	dev.mu.Unlock()
	return sess
}

func devGetLiveness(sessionID string) ports.LivenessSession {
	dev.mu.Lock()
	sess, ok := dev.sessions[sessionID]
	if !ok {
		// Hosted session created outside this process; treat unknown sessions as passed in dev.
		sess = ports.LivenessSession{ID: sessionID, Status: "passed", Live: true, Score: 97, UsableForFaceMatch: true}
	} else if sess.Status == "pending" {
		if strings.HasPrefix(strings.ToUpper(sessionID), "FAIL") {
			sess.Status = "failed"
			sess.Live = false
			sess.Score = 41
		} else {
			sess.Status = "passed"
			sess.Live = true
			sess.Score = 97
			sess.UsableForFaceMatch = true
		}
		dev.sessions[sessionID] = sess
	}
	dev.mu.Unlock()
	return sess
}

func devFaceMatch(cleanNIN, livenessSessionID string) ports.FaceMatchResult {
	if strings.TrimSpace(livenessSessionID) == "" {
		return ports.FaceMatchResult{
			ProviderRef: "BYTID-DEV-FM",
			Status:      "unavailable",
			Reason:      "a passed liveness session is required for face-match",
		}
	}
	sess := devGetLiveness(livenessSessionID)
	res := ports.FaceMatchResult{
		ProviderRef:    "BYTID-DEV-FM-" + cleanNIN[6:],
		LivenessPassed: sess.Status == "passed" && sess.Live,
	}
	if !res.LivenessPassed {
		res.Status = "not_matched"
		res.Score = 0
		res.Reason = "liveness session was not passed"
		return res
	}
	res.Status = "matched"
	res.Matched = true
	res.Score = 96
	return res
}
