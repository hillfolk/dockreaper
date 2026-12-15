package client

import "github.com/go-resty/resty/v2"

type Client struct {
	*resty.Client
}

func NewClient(baseUrl string) *Client {
	c := resty.New()
	c.SetBaseURL(baseUrl)
	c.SetHeader("accept", "application/json")

	return &Client{
		Client: c,
	}
}
