package arabybot_test

import (
	"context"
	"fmt"
	"log"
	"os"

	arabybot "github.com/arabybot/arabybot-go"
)

func ExampleClient_SendTemplate() {
	client := arabybot.New(os.Getenv("ARABYBOT_SEND_KEY"))
	sent, err := client.SendTemplate(context.Background(), arabybot.Template{
		To:        "966501234567",
		Name:      "order_shipped",
		Language:  "ar",
		Variables: []string{"Sara", "1042"},
		Reference: "order-1042-shipped",
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(sent.ID, sent.Status)
}

func ExampleClient_VerifyOTP() {
	client := arabybot.New("", arabybot.WithOTP(os.Getenv("ARABYBOT_OTP_PUBLIC_KEY"), os.Getenv("ARABYBOT_OTP_SECRET")))
	sent, err := client.SendOTP(context.Background(), arabybot.OTPRequest{Phone: "201001234567", Lang: "ar"})
	if err != nil {
		log.Fatal(err)
	}
	if err := client.VerifyOTP(context.Background(), sent.RequestID, "482913"); arabybot.Code(err) == "invalid_code" {
		fmt.Println("That code is wrong.")
	}
}
